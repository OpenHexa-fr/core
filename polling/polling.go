// Package polling fait tourner une ingestion périodique en tâche de fond.
package polling

import (
	"context"
	"log/slog"
	"time"
)

// Loop lance `ingest` toutes les `interval`, sans jamais s'arrêter sur une
// erreur ; elle ne rend la main que lorsque `ctx` est annulé.
//
// Si `skipInitial` retourne true (typiquement : l'index a déjà des données), le
// premier passage immédiat est sauté au profit du prochain intervalle : un
// redémarrage ne relance pas une ingestion volumineuse déjà faite.
func Loop(
	ctx context.Context, name string, interval time.Duration,
	skipInitial func(context.Context) bool, ingest func(context.Context) error,
) {
	run := func() {
		if err := ingest(ctx); err != nil && ctx.Err() == nil {
			slog.Error(name+"_polling_failed", "error", err.Error())
		}
	}
	if skipInitial != nil && skipInitial(ctx) {
		slog.Info(name+"_polling_initial_run_skipped", "reason", "index_already_populated")
	} else {
		run()
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
