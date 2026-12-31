package adapter

import (
	"github.com/termclash/termclash/internal/model"
	"strings"
	"testing"
)

func TestTUNGuard(t *testing.T) {
	for _, core := range model.SupportedCores {
		if _, err := TUNConfig(core, []byte("{}"), "invalid"); err == nil {
			t.Fatal("invalid peer")
		}
		data, err := TUNConfig(core, []byte("{}"), "2001:db8::12")
		if err != nil || !strings.Contains(string(data), "2001:db8::12/128") {
			t.Fatalf("missing management exclusion: %v", err)
		}
		if _, err = TUNConfig(core, data, ""); err == nil {
			t.Fatal("existing TUN replaced")
		}
	}
}
