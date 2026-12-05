package observability

import (
	"context"
	"log"
	"time"

	"eve/internal/model"
)

type contextKey struct{}

type operation struct {
	session string
	stage   string
}

func WithSession(ctx context.Context, session string) context.Context {
	current, _ := ctx.Value(contextKey{}).(operation)
	current.session = session
	return context.WithValue(ctx, contextKey{}, current)
}

func WithStage(ctx context.Context, stage string) context.Context {
	current, _ := ctx.Value(contextKey{}).(operation)
	current.stage = stage
	return context.WithValue(ctx, contextKey{}, current)
}

type observedGenerator struct {
	generator model.Generator
	role      string
	interval  time.Duration
}

func Generator(generator model.Generator, role string) model.Generator {
	if generator == nil {
		return nil
	}
	return &observedGenerator{generator: generator, role: role, interval: 30 * time.Second}
}

func (g *observedGenerator) Generate(ctx context.Context, prompt string) (string, error) {
	current, _ := ctx.Value(contextKey{}).(operation)
	started := time.Now()
	log.Printf("generation event=start session=%q stage=%q role=%s prompt_bytes=%d", current.session, current.stage, g.role, len(prompt))
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(g.interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				log.Printf("generation event=heartbeat session=%q stage=%q role=%s elapsed=%s", current.session, current.stage, g.role, time.Since(started).Round(time.Second))
			}
		}
	}()
	response, err := func() (string, error) {
		defer func() { close(stop); <-done }()
		return g.generator.Generate(ctx, prompt)
	}()
	status := "ok"
	if err != nil {
		status = "error"
	}
	log.Printf("generation event=complete session=%q stage=%q role=%s status=%s duration=%s", current.session, current.stage, g.role, status, time.Since(started).Round(time.Millisecond))
	return response, err
}
