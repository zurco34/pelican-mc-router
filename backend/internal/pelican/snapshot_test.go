package pelican

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerSnapshotRejectsIncompletePagination(t *testing.T) {
	for _, tt := range []struct {
		name, body        string
		wantErr, complete bool
	}{
		{"missing metadata", `{"data":[{"attributes":{"uuid":"a"}}]}`, false, false},
		{"valid single page", `{"data":[{"attributes":{"uuid":"a"}}],"meta":{"pagination":{"current_page":1,"total_pages":1,"total":1}}}`, false, true},
		{"truncated listing", `{"data":[],"meta":{"pagination":{"current_page":1,"total_pages":1,"total":4}}}`, true, false},
		{"wrong page", `{"data":[],"meta":{"pagination":{"current_page":3,"total_pages":3,"total":0}}}`, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tt.body)) }))
			defer panel.Close()
			client, err := NewClient(Config{BaseURL: panel.URL, APIKey: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			_, complete, err := client.ListServerSnapshot(t.Context(), false)
			if (err != nil) != tt.wantErr || complete != tt.complete {
				t.Fatal("incorrect authoritative listing decision")
			}
		})
	}
}
