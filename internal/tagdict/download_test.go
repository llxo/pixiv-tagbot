package tagdict

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadParsesJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"name":"風景","cn_name":"风景","en_name":"Scenery","posts":329936},
			{"name":"初音ミク","cn_name":"初音未来","en_name":"Hatsune Miku","posts":745247},
			{"name":"风景","cn_name":"风景","en_name":"Scenery","posts":11789},
			{"name":"空","cn_name":"","en_name":"Sky","posts":91100}
		]`))
	}))
	defer srv.Close()
	entries, err := Download(context.Background(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries=%d want 3: %+v", len(entries), entries)
	}
	wantNames := []string{"初音ミク", "風景", "风景"}
	for i, want := range wantNames {
		if entries[i].Name != want {
			t.Fatalf("entries[%d].Name=%q want %q (entries=%+v)", i, entries[i].Name, want, entries)
		}
	}
	if entries[0].CNName != "初音未来" || entries[0].Posts != 745247 {
		t.Fatalf("first entry=%+v", entries[0])
	}
}

func TestDownloadHandlesQuotes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"name":"\"Ippon\" Again!","cn_name":"再来一次！","posts":311},
			{"name":"戦慄のタツマキ","cn_name":"战栗的龙卷","en_name":"Tatsumaki \"Terrible Tornado\"","posts":22370}
		]`))
	}))
	defer srv.Close()
	entries, err := Download(context.Background(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries=%d want 2: %+v", len(entries), entries)
	}
	if entries[0].Name != "戦慄のタツマキ" || entries[0].Posts != 22370 {
		t.Fatalf("first entry=%+v", entries[0])
	}
	if entries[1].Name != `"Ippon" Again!` || entries[1].Posts != 311 {
		t.Fatalf("second entry=%+v", entries[1])
	}
}

func TestDownloadRejectsBadResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	defer srv.Close()
	if _, err := Download(context.Background(), srv.Client(), srv.URL); err == nil {
		t.Fatal("expected error for non-200 response")
	}

	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"error":"not an array"}`))
	}))
	defer invalid.Close()
	if _, err := Download(context.Background(), invalid.Client(), invalid.URL); err == nil {
		t.Fatal("expected error for non-array root")
	}
}
