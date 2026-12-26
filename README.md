# openhexa-core

Couche partagée d'accès à Elasticsearch pour les backends OpenHexa (`immo-back`, `essence-back`), en Go.

Cette librairie ne contient **aucune logique métier**. Elle fournit uniquement :

| Package | Contenu |
|---|---|
| `config` | lecture de la configuration (`ES_URL`, `ES_API_KEY`, `ES_USER`, `ES_PASSWORD`, `ES_INDEX_PREFIX`), chargeur de `.env` |
| `es` | client avec retry et health check, types de mapping, gestion d'index/alias/ILM, ingestion bulk idempotente, recherche paginée |
| `pagination` | curseurs opaques base64 pour `search_after` |
| `httpx` | CORS d'une API publique en lecture seule, journal d'accès, erreurs 422, lecture de nombres finis |
| `polling` | boucle d'ingestion périodique (premier passage sauté si l'index est déjà peuplé) |
| `models` | enveloppe de réponse paginée générique `PaginatedResponse[T]` |
| `estest` | faux serveur Elasticsearch pour les tests unitaires des backends |

Elasticsearch reste manipulé en JSON brut (`map[string]any`) : les requêtes métier
(scripts Painless, agrégations `composite`, `geo_distance`...) sont des documents JSON.
Le client est `go-elasticsearch` **v9**, aligné sur le cluster (9.x) : aucun mode de
compatibilité (`ELASTIC_CLIENT_APIVERSIONING`) n'est nécessaire.

Les index et data streams sont créés **sans réplique** (`es.SingleNodeSettings`) : le
cluster n'a qu'un nœud, une réplique n'y trouverait jamais de place et le laisserait
« yellow » en permanence. À revoir si un deuxième nœud rejoint le cluster.

## Installation

```bash
go get github.com/openhexa-fr/core@latest
```

Tant qu'aucun tag n'est publié, un backend peut pointer sur un checkout local :

```bash
go mod edit -replace github.com/openhexa-fr/core=../core
```

## Utilisation

```go
settings, _ := config.LoadESSettings()
client, err := es.Connect(ctx, settings) // attend le cluster, backoff exponentiel (~100 s max)

es.CreateIndex(ctx, client, "openhexa-stations-000001", mapping, nil)
es.EnsureAlias(ctx, client, "openhexa-stations", "openhexa-stations-000001")

// Ingestion idempotente : l'`_id` est déterministe, une ré-ingestion écrase.
docs := []es.Document{{"_id": es.MakeDocumentID(stationID), "ville": "Paris"}}
ok, failed, err := es.BulkIndex(ctx, client, "openhexa-stations", slices.Values(docs))

// Recherche paginée par `search_after` (jamais de from/size).
page, err := es.Paginate(ctx, client, es.PaginateParams{
	Index: "openhexa-stations",
	Query: query,
	// Toujours finir par un champ unique et stable : `_seq_no` change à chaque réécriture.
	Sort:  []map[string]any{{"gazole": "asc"}, {"station_id": "asc"}},
	Size:  20,
})
response, err := models.FromPage[Station](page)
```

### `_id` déterministes

`es.MakeDocumentID` joint ses parts (chaînes ou entiers) par `|` et en garde les
16 premiers caractères hexadécimaux du SHA-256. Le rendu est celui de l'ancienne
version Python : les `_id` déjà indexés restent valides.

## Développement

```bash
go vet ./...
go test -race ./...
```
