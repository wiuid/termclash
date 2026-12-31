package cli

import (
	"bytes"
	"github.com/termclash/termclash/internal/model"
	"strings"
	"testing"
)

func TestProfileJSONOmitsSubscription(t *testing.T) {
	p := model.Profile{ID: "demo", SourceURL: "sensitive-path"}
	for _, v := range []any{p, []model.Profile{p}} {
		var b bytes.Buffer
		a := cliApp{out: &b}
		if err := a.emitJSON(v); err != nil || strings.Contains(b.String(), "sensitive") || !strings.Contains(b.String(), "demo") {
			t.Fatal("unexpected profile output")
		}
	}
}
