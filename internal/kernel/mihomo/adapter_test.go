package mihomo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

func TestAdapterConnectionTraffic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connections" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"downloadTotal":9,"connections":[{"id":"a","upload":3,"download":7,"chains":["HK 01","香港","节点选择"],"rule":"Match"},{"id":"b","upload":0,"download":1,"chains":["DIRECT"]}]}`))
	}))
	defer srv.Close()
	a := &Adapter{Client: &Client{BaseURL: srv.URL}}
	got, err := a.ConnectionTraffic(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []kernel.ConnTraffic{
		{ID: "a", Chains: []string{"HK 01", "香港", "节点选择"}, Upload: 3, Download: 7},
		{ID: "b", Chains: []string{"DIRECT"}, Download: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConnectionTraffic = %+v", got)
	}

	bad := &Adapter{Client: &Client{BaseURL: "http://127.0.0.1:1"}}
	if _, err := bad.ConnectionTraffic(context.Background()); err == nil {
		t.Error("内核不通时应返回错误")
	}
}
