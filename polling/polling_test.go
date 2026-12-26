package polling

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func run(t *testing.T, interval time.Duration, populated bool, ingest func(context.Context) error, runFor time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), runFor)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		Loop(ctx, "test", interval, func(context.Context) bool { return populated }, ingest)
	}()
	select {
	case <-done:
	case <-time.After(runFor + 2*time.Second):
		t.Fatal("Loop ne s'arrête pas à l'annulation du contexte")
	}
}

func TestLoopSkipsTheInitialRunWhenIndexIsPopulated(t *testing.T) {
	var calls atomic.Int32
	run(t, time.Hour, true, func(context.Context) error { calls.Add(1); return nil }, 100*time.Millisecond)
	if calls.Load() != 0 {
		t.Errorf("%d ingestions, attendu 0 (index déjà peuplé, intervalle non écoulé)", calls.Load())
	}
}

func TestLoopRunsInitiallyWhenIndexIsEmpty(t *testing.T) {
	var calls atomic.Int32
	run(t, time.Hour, false, func(context.Context) error { calls.Add(1); return nil }, 100*time.Millisecond)
	if calls.Load() != 1 {
		t.Errorf("%d ingestions, attendu 1", calls.Load())
	}
}

func TestLoopKeepsRunningAfterErrors(t *testing.T) {
	var calls atomic.Int32
	run(t, 10*time.Millisecond, false, func(context.Context) error {
		calls.Add(1)
		return errors.New("réseau")
	}, 200*time.Millisecond)
	if calls.Load() < 3 {
		t.Errorf("%d ingestions : la boucle ne doit jamais s'arrêter sur une erreur", calls.Load())
	}
}
