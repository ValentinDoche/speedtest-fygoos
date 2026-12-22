package speedtest

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnAnswerThatCannotBeWrittenIsAnError(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusOK, math.Inf(1))
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusInternalServerError || got["error"] == "" {
		t.Fatalf("code %d, body %q", w.Code, w.Body)
	}
}
