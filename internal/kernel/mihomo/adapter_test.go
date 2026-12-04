package mihomo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jinglu99/junction/internal/kernel"
)

func TestAdapter(t *testing.T) {
	reloaded := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reloaded = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	var ran []string
	a := &Adapter{
		Validator: Validator{Bin: "mihomo", DataDir: "/d", Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			ran = append([]string{name}, args...)
			return nil, nil
		}},
		Client: &Client{BaseURL: srv.URL},
	}
	if a.Name() != kernel.Mihomo {
		t.Errorf("Name = %q", a.Name())
	}
	r, err := a.Render(validateSnapshot(), kernel.RenderOptions{Controller: "127.0.0.1:9090"})
	if err != nil || len(r.Config) == 0 {
		t.Fatalf("Render: %v", err)
	}
	path := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(path, r.Config, 0o600)
	if errs := a.Validate(context.Background(), path, r.Lines); errs != nil || len(ran) == 0 || ran[len(ran)-1] != path {
		t.Errorf("Validate: %v %v", errs, ran)
	}
	if err := a.Apply(context.Background(), path); err != nil || reloaded != "/configs" {
		t.Errorf("Apply: %v %q", err, reloaded)
	}
}
