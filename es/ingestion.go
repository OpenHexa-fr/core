package es

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/elastic/go-elasticsearch/v9"
	"github.com/elastic/go-elasticsearch/v9/esutil"
)

const documentIDLength = 16

// Document est un document à indexer : un objet JSON portant sa clé `_id`
// (voir MakeDocumentID), qui n'est pas indexée dans le `_source`.
type Document = map[string]any

// MakeDocumentID construit un `_id` déterministe à partir de `parts` jointes
// par `|`.
//
// Garantit l'idempotence de l'ingestion : les mêmes parts produisent toujours
// le même `_id`, donc une ré-ingestion écrase le document existant plutôt que
// d'en créer un doublon. Le hash SHA-256 est tronqué à 16 caractères
// hexadécimaux. Les parts sont des chaînes ou des entiers : leur rendu est
// celui de l'ancienne version Python, les `_id` déjà indexés restent valides.
func MakeDocumentID(parts ...any) string {
	rendered := make([]string, len(parts))
	for i, part := range parts {
		rendered[i] = fmt.Sprint(part)
	}
	sum := sha256.Sum256([]byte(strings.Join(rendered, "|")))
	return hex.EncodeToString(sum[:])[:documentIDLength]
}

// BulkIndex indexe `docs` en masse dans `indexAlias`.
//
// L'écriture se fait toujours via l'alias, jamais directement sur un index
// nommé. Chaque document doit porter une clé `_id` de type string (voir
// MakeDocumentID). Un document dont l'`_id` existe déjà est remplacé. Les
// documents sont consommés au fil de l'eau : une source volumineuse n'a pas
// besoin d'être chargée en mémoire.
//
// Retourne le nombre de succès et d'échecs unitaires. Une erreur n'est retournée
// que pour un problème qui empêche l'écriture elle-même (document sans `_id`,
// transport, contexte annulé) ; les compteurs restent alors valides.
func BulkIndex(
	ctx context.Context, client *elasticsearch.Client, indexAlias string, docs iter.Seq[Document],
) (success, failed int, err error) {
	result, err := bulk(ctx, client, indexAlias, "index", docs)
	if result.failed > 0 {
		slog.Warn("elasticsearch_bulk_index_errors", "index_alias", indexAlias, "errors", result.failed)
	}
	return result.success, result.failed, err
}

// BulkCreate ajoute `docs` à `target` (data stream ou alias) sans jamais
// écraser un document existant : action `create`, seule acceptée par un data
// stream.
//
// Un document dont l'`_id` existe déjà dans l'index d'écriture est compté
// dans `duplicates` et non comme un échec : renvoyer deux fois le même
// document est sans effet. Dans un data stream, cette garantie ne vaut que pour
// l'index d'écriture courant ; voir ExistingIDs pour filtrer en amont.
func BulkCreate(
	ctx context.Context, client *elasticsearch.Client, target string, docs iter.Seq[Document],
) (created, duplicates, failed int, err error) {
	result, err := bulk(ctx, client, target, "create", docs)
	if result.failed > 0 {
		slog.Warn("elasticsearch_bulk_create_errors", "target", target, "errors", result.failed)
	}
	return result.success, result.conflicts, result.failed, err
}

// BulkUpdate applique des mises à jour partielles (action `update` + `doc`) :
// chaque document porte son `_id` et les seuls champs à modifier. Un `_id`
// absent de l'index compte comme un échec.
func BulkUpdate(
	ctx context.Context, client *elasticsearch.Client, indexAlias string, docs iter.Seq[Document],
) (success, failed int, err error) {
	result, err := bulk(ctx, client, indexAlias, "update", docs)
	if result.failed > 0 {
		slog.Warn("elasticsearch_bulk_update_errors", "index_alias", indexAlias, "errors", result.failed,
			"example", result.example)
	}
	return result.success, result.failed, err
}

type bulkResult struct {
	success, conflicts, failed int
	// example décrit le premier échec unitaire, pour le diagnostic.
	example string
}

func bulk(
	ctx context.Context, client *elasticsearch.Client, target, action string, docs iter.Seq[Document],
) (bulkResult, error) {
	var (
		mu       sync.Mutex
		firstErr error
		result   bulkResult
	)
	indexer, err := esutil.NewBulkIndexer(esutil.BulkIndexerConfig{
		Client: client,
		OnError: func(_ context.Context, e error) {
			mu.Lock()
			defer mu.Unlock()
			if firstErr == nil {
				firstErr = e
			}
		},
	})
	if err != nil {
		return result, err
	}

	// Les échecs d'un flush entier (transport) ne passent pas par OnFailure :
	// les totaux viennent des statistiques de l'indexer, OnFailure ne sert
	// qu'à isoler les conflits (409) d'un `create`.
	onFailure := func(_ context.Context, item esutil.BulkIndexerItem, res esutil.BulkIndexerResponseItem, _ error) {
		mu.Lock()
		defer mu.Unlock()
		if action == "create" && res.Status == 409 {
			result.conflicts++
			return
		}
		if result.example == "" {
			result.example = fmt.Sprintf("%s : %d %s %s", item.DocumentID, res.Status, res.Error.Type, res.Error.Reason)
		}
	}

	var addErr error
	for doc := range docs {
		item, e := toBulkItem(target, action, doc)
		if e == nil {
			item.OnFailure = onFailure
			e = indexer.Add(ctx, item)
		}
		if e != nil {
			addErr = e
			break
		}
	}

	closeErr := indexer.Close(ctx)
	stats := indexer.Stats()
	mu.Lock()
	defer mu.Unlock()
	result.success = int(stats.NumIndexed + stats.NumCreated + stats.NumUpdated)
	result.failed = int(stats.NumFailed) - result.conflicts
	return result, joinDistinct(addErr, closeErr, firstErr)
}

func toBulkItem(target, action string, doc Document) (esutil.BulkIndexerItem, error) {
	id, ok := doc["_id"].(string)
	if !ok || id == "" {
		return esutil.BulkIndexerItem{}, errors.New("es: document sans clé `_id` de type string")
	}
	source := maps.Clone(doc)
	delete(source, "_id")
	var body any = source
	if action == "update" {
		body = map[string]any{"doc": source}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return esutil.BulkIndexerItem{}, fmt.Errorf("es: document %s non sérialisable : %w", id, err)
	}
	// La cible figure dans chaque action (et non dans l'URL) : une écriture ne
	// peut ainsi jamais viser autre chose que la cible demandée.
	return esutil.BulkIndexerItem{
		Action: action, Index: target, DocumentID: id, Body: bytes.NewReader(payload),
	}, nil
}

// joinDistinct réunit les erreurs non nulles en écartant les doublons : une
// annulation de contexte remonte sinon trois fois, par trois chemins.
func joinDistinct(errs ...error) error {
	var distinct []error
	for _, err := range errs {
		if err == nil {
			continue
		}
		if !slices.ContainsFunc(distinct, func(seen error) bool { return seen == err || seen.Error() == err.Error() }) {
			distinct = append(distinct, err)
		}
	}
	return errors.Join(distinct...)
}
