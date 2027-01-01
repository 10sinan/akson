package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// The UI reads "line" from every log event. A crashed app often prints blank lines, and an
// event without "line" took the whole page down, hiding the rollback button.
func TestDeployLog_BlankLineIsNotSentWithoutLine(t *testing.T) {
	var sent []string
	d := &deployRun{emit: func(ev DeployEvent) {
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, string(b))
	}}

	d.log("before")
	d.log("")
	d.log("after")

	for _, ev := range sent {
		if !strings.Contains(ev, `"line"`) {
			t.Errorf("log event without a line: %s", ev)
		}
	}
	if len(sent) != 2 {
		t.Errorf("sent %d events, want 2: %v", len(sent), sent)
	}
	if got := strings.Join(d.logs, "\n"); got != "before\n\nafter" {
		t.Errorf("stored log = %q, the blank line should be kept", got)
	}
}
