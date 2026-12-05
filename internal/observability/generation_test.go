package observability

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"time"
)

type blockingGenerator struct {
	started chan struct{}
	release chan struct{}
	err     error
}

func (g *blockingGenerator) Generate(_ context.Context, _ string) (string, error) {
	close(g.started)
	<-g.release
	return "response", g.err
}

func TestGenerationHeartbeatAndCompletion(t *testing.T) {
	previous := log.Writer()
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(previous)

	generator := &blockingGenerator{started: make(chan struct{}), release: make(chan struct{}), err: errors.New("failure")}
	observed := &observedGenerator{generator: generator, role: "extraction", interval: time.Millisecond}
	ctx := WithStage(WithSession(context.Background(), "session-1"), "extraction_window_1_of_2")
	result := make(chan error, 1)
	go func() { _, err := observed.Generate(ctx, "private prompt"); result <- err }()
	<-generator.started
	time.Sleep(15 * time.Millisecond)
	close(generator.release)
	if err := <-result; !errors.Is(err, generator.err) {
		t.Fatalf("got error %v", err)
	}
	logs := output.String()
	for _, expected := range []string{"event=start", "event=heartbeat", "event=complete", `session="session-1"`, `stage="extraction_window_1_of_2"`, "role=extraction", "status=error", "prompt_bytes=14"} {
		if !strings.Contains(logs, expected) {
			t.Errorf("missing %q in %s", expected, logs)
		}
	}
	if strings.Contains(logs, "private prompt") {
		t.Fatal("prompt content was logged")
	}
	if strings.LastIndex(logs, "event=heartbeat") > strings.Index(logs, "event=complete") {
		t.Fatal("heartbeat after completion")
	}
}

func TestGeneratorPreservesNil(t *testing.T) {
	if Generator(nil, "review") != nil {
		t.Fatal("nil generator must remain nil")
	}
}
