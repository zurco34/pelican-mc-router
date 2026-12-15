package pelican

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListServers(t *testing.T) {
	requestedPages := make([]string, 0, 2)

	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			page := r.URL.Query().Get("page")
			requestedPages = append(requestedPages, page)

			w.Header().Set("Content-Type", "application/json")

			switch page {
			case "1":
				writeServerListResponse(t, w, ListResponse[ServerResource]{
					Object: "list",
					Data: []ServerResource{
						{
							Object: "server",
							Attributes: ServerAttributes{
								ID:   1,
								UUID: "server-one",
								Name: "Server One",
							},
						},
					},
					Meta: ResponseMeta{
						Pagination: Pagination{
							Total:       2,
							Count:       1,
							PerPage:     1,
							CurrentPage: 1,
							TotalPages:  2,
						},
					},
				})

			case "2":
				writeServerListResponse(t, w, ListResponse[ServerResource]{
					Object: "list",
					Data: []ServerResource{
						{
							Object: "server",
							Attributes: ServerAttributes{
								ID:   2,
								UUID: "server-two",
								Name: "Server Two",
							},
						},
					},
					Meta: ResponseMeta{
						Pagination: Pagination{
							Total:       2,
							Count:       1,
							PerPage:     1,
							CurrentPage: 2,
							TotalPages:  2,
						},
					},
				})

			default:
				t.Errorf("unexpected page: %q", page)
				http.Error(
					w,
					"unexpected page",
					http.StatusBadRequest,
				)
			}
		},
	))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL: server.URL + "/api/application",
		APIKey:  "test-token",
	})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	servers, err := client.ListServers(context.Background())
	if err != nil {
		t.Fatalf("ListServers() error = %v", err)
	}

	if len(servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(servers))
	}

	if servers[0].Attributes.UUID != "server-one" {
		t.Errorf(
			"unexpected first server UUID: %q",
			servers[0].Attributes.UUID,
		)
	}

	if servers[1].Attributes.UUID != "server-two" {
		t.Errorf(
			"unexpected second server UUID: %q",
			servers[1].Attributes.UUID,
		)
	}

	if len(requestedPages) != 2 {
		t.Fatalf(
			"expected 2 page requests, got %d",
			len(requestedPages),
		)
	}

	if requestedPages[0] != "1" || requestedPages[1] != "2" {
		t.Fatalf(
			"unexpected requested pages: %v",
			requestedPages,
		)
	}
}

func writeServerListResponse(
	t *testing.T,
	w http.ResponseWriter,
	response ListResponse[ServerResource],
) {
	t.Helper()

	if err := json.NewEncoder(w).Encode(response); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func TestServerAllocationIncludeIsRequested(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include") != "allocations" || r.URL.Query().Get("page") != "1" {
			t.Error("missing server allocation relationship query")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"attributes":{"uuid":"server-uuid","allocation":1},"relationships":{"allocations":{"data":[{"attributes":{"id":2,"ip":"192.0.2.7","port":25566}}]}}}]}`))
	}))
	defer panel.Close()
	client, err := NewClient(Config{BaseURL: panel.URL, APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	servers, err := client.ListServersWithAllocations(t.Context())
	if err != nil || len(servers) != 1 || len(servers[0].Relationships.Allocations.Data) != 1 || servers[0].Relationships.Allocations.Data[0].Attributes.ID != 2 {
		t.Fatal("allocation relationship lost")
	}
}
