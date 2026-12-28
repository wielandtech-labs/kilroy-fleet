// SPDX-License-Identifier: AGPL-3.0-or-later

package taghelp

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestPageIsCompleteAndLoadsNothing(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/t/aebagbafaydqqcikbmga2dqpca", nil))
	body := rec.Body.String()
	for _, used := range regexp.MustCompile(`\.Text\.(\w+)`).FindAllStringSubmatch(page, -1) {
		if !strings.Contains(string(english), `"`+used[1]+`"`) {
			t.Errorf("en.json has no %s", used[1])
		}
	}
	for _, wrong := range []string{"src=", "href=", "<script", "ZgotmplZ", "no value"} {
		if strings.Contains(body, wrong) {
			t.Errorf("the page has %q", wrong)
		}
	}
	if !strings.Contains(body, "<style>"+style+"</style>") {
		t.Error("the style is not the one that the policy allows")
	}
}
