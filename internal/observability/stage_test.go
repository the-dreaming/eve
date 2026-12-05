package observability

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestStageLogsCompletionDuration(t *testing.T) {
	previous := log.Writer()
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(previous)

	complete := Stage("session-1", "extraction")
	complete(errors.New("failure"))

	logs := output.String()
	for _, expected := range []string{"stage=extraction event=start", "stage=extraction event=complete status=error", "duration="} {
		if !strings.Contains(logs, expected) {
			t.Errorf("missing %q in %s", expected, logs)
		}
	}
}
