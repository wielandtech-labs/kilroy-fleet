// SPDX-License-Identifier: AGPL-3.0-or-later

package logs_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
)

func TestLogger(t *testing.T) {
	var out bytes.Buffer
	logger := logs.New(&out, slog.LevelInfo).With("area", "test")
	logger.Debug("hidden")
	logger.InfoContext(logs.WithRequestID(t.Context(), "abc"), "shown")

	var line map[string]any
	if err := json.Unmarshal(out.Bytes(), &line); err != nil { // also fails on a second line
		t.Fatalf("not one JSON line: %v\n%s", err, out.String())
	}
	if line["msg"] != "shown" || line["request_id"] != "abc" || line["area"] != "test" {
		t.Errorf("line = %v", line)
	}
	if at, _ := line["time"].(string); !strings.HasSuffix(at, "Z") {
		t.Errorf("time = %q, want UTC", at)
	}
}
