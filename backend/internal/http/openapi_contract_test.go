package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

func TestOpenAPIContractMatchesRegisteredRoutes(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load OpenAPI document: %v", err)
	}
	if err := document.Validate(context.Background()); err != nil {
		t.Fatalf("validate OpenAPI document: %v", err)
	}

	server := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
	registered := map[string]bool{}
	routes, ok := server.Router().(chi.Routes)
	if !ok {
		t.Fatal("server router does not expose registered routes")
	}
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		registered[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatalf("walk registered routes: %v", err)
	}

	specified := map[string]*openapi3.Operation{}
	operationIDs := map[string]string{}
	for path, item := range document.Paths.Map() {
		for method, operation := range item.Operations() {
			method = strings.ToUpper(method)
			specified[method+" "+path] = operation
			if operation.OperationID == "" {
				t.Errorf("%s %s has no operationId", method, path)
			} else if previous, duplicate := operationIDs[operation.OperationID]; duplicate {
				t.Errorf("operationId %q is duplicated by %s and %s %s", operation.OperationID, previous, method, path)
			} else {
				operationIDs[operation.OperationID] = method + " " + path
			}
			for _, parameter := range item.Parameters {
				if parameter.Value == nil || parameter.Value.In != "path" || !strings.Contains(path, "{"+parameter.Value.Name+"}") {
					continue
				}
				if !parameter.Value.Required {
					t.Errorf("path parameter %q for %s %s is not required", parameter.Value.Name, method, path)
				}
			}
		}
	}
	for route := range registered {
		if _, ok := specified[route]; !ok {
			t.Errorf("registered route %s is absent from OpenAPI", route)
		}
	}
	for route, operation := range specified {
		if !registered[route] {
			t.Errorf("OpenAPI route %s is not registered", route)
		}
		if route != "GET /health" && route != "GET /ready" && route != "GET /metrics" && route != "GET /setup" && route != "GET /status" && (operation.Security == nil || len(*operation.Security) == 0) {
			t.Errorf("management route %s has no security requirement", route)
		}
	}
}

func TestOpenAPIOperationalResponseConformance(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load OpenAPI document: %v", err)
	}
	metrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte("test_metric 1\n"))
	})
	server := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), metrics)
	for _, test := range []struct {
		method, path, contentType string
		status                    int
	}{
		{http.MethodGet, "/health", "text/plain", http.StatusOK},
		{http.MethodGet, "/ready", "application/json", http.StatusServiceUnavailable},
		{http.MethodGet, "/metrics", "text/plain", http.StatusOK},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.Router().ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d", recorder.Code, test.status)
			}
			if !strings.HasPrefix(recorder.Header().Get("Content-Type"), test.contentType) {
				t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
			}
			item := document.Paths.Find(test.path)
			if item == nil || item.GetOperation(test.method) == nil {
				t.Fatalf("OpenAPI operation missing")
			}
			if item.GetOperation(test.method).Responses.Value(strconv.Itoa(test.status)) == nil {
				t.Fatalf("OpenAPI response %d missing", test.status)
			}
		})
	}
}

func TestOpenAPIManualReconcileUnavailableResponse(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
	recorder := httptest.NewRecorder()
	server.Router().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/dashboard/reconcile", nil))
	if recorder.Code != http.StatusNotFound || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status/content type = %d/%q, want 404/application/json", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	operation := document.Paths.Find("/api/v1/dashboard/reconcile").GetOperation(http.MethodPost)
	if operation.Responses.Value(strconv.Itoa(http.StatusNotFound)) == nil {
		t.Fatal("OpenAPI manual reconciliation 404 response is missing")
	}
}

func TestOpenAPISettingsBeforeSetupConflictResponse(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	operation := document.Paths.Find("/api/v1/settings").GetOperation(http.MethodPut)
	if operation.Responses.Value(strconv.Itoa(http.StatusConflict)) == nil {
		t.Fatal("OpenAPI settings update 409 response is missing")
	}
}

func TestOpenAPIRoutePolicyRequestsAreOperationSpecific(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	create := document.Paths.Find("/api/v1/route-policies").GetOperation(http.MethodPost).RequestBody.Value.Content.Get("application/json").Schema.Value
	update := document.Paths.Find("/api/v1/route-policies/{serverUUID}").GetOperation(http.MethodPut).RequestBody.Value.Content.Get("application/json").Schema.Value
	if _, ok := create.Properties["server_uuid"]; !ok || create.Properties["revision"] != nil {
		t.Fatal("create schema must require server_uuid and omit revision")
	}
	if _, ok := update.Properties["server_uuid"]; ok || update.Properties["revision"] == nil {
		t.Fatal("update schema must take server_uuid from the path and require revision")
	}
}

func TestOpenAPISeparatesStrictRequestsFromAdditiveResponses(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	strict := document.Components.Schemas["SettingsRequest"].Value.AdditionalProperties
	if strict.Has == nil || *strict.Has || strict.Schema != nil {
		t.Fatal("settings requests must reject unknown fields")
	}
	for _, name := range []string{"ActionHistory", "ManualReconcile"} {
		if has := document.Components.Schemas[name].Value.AdditionalProperties.Has; has != nil && *has {
			t.Fatalf("%s response must permit additive fields", name)
		}
	}
}

func TestOpenAPIRouteAuthorizationClassesAreExplicit(t *testing.T) {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	classes := map[string]string{
		"GET /health":                                "public",
		"GET /status":                                "public",
		"GET /ready":                                 "public",
		"GET /metrics":                               "public",
		"GET /api/v1/setup":                          "bootstrapBearer",
		"POST /api/v1/setup":                         "bootstrapBearer",
		"GET /api/v1/status":                         "oidcBearer",
		"GET /":                                      "oidcBearer",
		"GET /dashboard/servers":                     "oidcBearer",
		"GET /dashboard/panels":                      "oidcBearer",
		"GET /api/v1/panels":                         "oidcBearer",
		"PUT /api/v1/panels":                         "oidcBearer",
		"POST /api/v1/panels/test":                   "oidcBearer",
		"DELETE /api/v1/panels/{id}":                 "oidcBearer",
		"GET /dashboard/servers/{serverUUID}":        "oidcBearer",
		"GET /dashboard/routes":                      "oidcBearer",
		"GET /api/v1/inventory":                      "oidcBearer",
		"GET /dashboard":                             "oidcBearer",
		"GET /api/v1/servers":                        "oidcBearer",
		"GET /api/v1/routes":                         "oidcBearer",
		"GET /api/v1/routes/preview":                 "oidcBearer",
		"GET /api/v1/route-policies":                 "oidcBearer",
		"POST /api/v1/route-policies":                "oidcBearer",
		"PUT /api/v1/route-policies/{serverUUID}":    "oidcBearer",
		"DELETE /api/v1/route-policies/{serverUUID}": "oidcBearer",
		"GET /api/v1/operational-history":            "oidcBearer",
		"GET /api/v1/action-history":                 "oidcBearer",
		"POST /api/v1/dashboard/reconcile":           "oidcBearer",
		"PUT /api/v1/settings":                       "oidcBearer",
	}
	for key, want := range classes {
		parts := strings.SplitN(key, " ", 2)
		operation := document.Paths.Find(parts[1]).GetOperation(parts[0])
		if operation == nil {
			t.Errorf("%s is absent from OpenAPI", key)
			continue
		}
		if want == "public" {
			if operation.Security != nil && len(*operation.Security) != 0 {
				t.Errorf("%s unexpectedly has security", key)
			}
			continue
		}
		if operation.Security == nil || len(*operation.Security) != 1 {
			t.Errorf("%s security = %#v, want %s", key, operation.Security, want)
			continue
		}
		if _, ok := (*operation.Security)[0][want]; !ok {
			t.Errorf("%s security = %#v, want %s", key, operation.Security, want)
		}
	}
}

func TestOpenAPIInventoryResponse(t *testing.T) {
	document, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	servers := []models.MinecraftServer{
		{UUID: "a", Name: "Test", BackendIP: "192.0.2.1", BackendPort: 25565},
		{UUID: "b", Name: "Other", Suspended: true},
	}
	for name, manager := range map[string]*runtime.Manager{
		"available":      cachedManager(t, servers, inventoryPolicies{{ServerUUID: "a", Aliases: []string{"alias.example.test"}}}),
		"empty":          cachedManager(t, nil, nil),
		"unavailable":    runtime.New(),
		"invalid policy": cachedManager(t, servers, inventoryPolicies{{ServerUUID: "a", PrimaryHostname: "bad host"}}),
	} {
		t.Run(name, func(t *testing.T) {
			server := NewServer(manager, &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
			rec := httptest.NewRecorder()
			server.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/inventory", nil))
			expected := http.StatusOK
			if name == "unavailable" {
				expected = http.StatusServiceUnavailable
			}
			if rec.Code != expected {
				t.Fatalf("status %d, want %d", rec.Code, expected)
			}
			var body any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			response := document.Paths.Find("/api/v1/inventory").Get.Responses.Value(strconv.Itoa(expected))
			schema := response.Value.Content.Get("application/json").Schema.Value
			if err := schema.VisitJSON(body); err != nil {
				t.Fatalf("inventory schema mismatch: %v", err)
			}
		})
	}
}

func TestOpenAPIManagedServerResponseSchemas(t *testing.T) {
	document, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]any{
		"ServerConfigurations": map[string]any{"configurations": []any{
			map[string]any{"id": "a", "revision": 1, "primary_hostname": "", "aliases": []any{}, "excluded": false, "configuration": nil},
			map[string]any{"id": "manual-a", "revision": 2, "primary_hostname": "a.example.test", "aliases": []any{}, "excluded": false, "configuration": map[string]any{
				"manual": true, "name": "Test", "backend_host": "192.0.2.8", "backend_port": 25565, "allocation_id": 0, "disabled": false, "force_minecraft": false,
			}},
		}},
		"ServerChange": map[string]any{"id": "a", "revision": 0, "routes": []any{}},
	} {
		if err := document.Components.Schemas[name].Value.VisitJSON(body); err != nil {
			t.Fatalf("response schema %s: %v", name, err)
		}
	}
	for _, path := range []string{"/api/v1/server-configurations", "/api/v1/server-configurations/preview", "/api/v1/server-configurations/{serverUUID}", "/api/v1/server-configurations/{serverUUID}/preview"} {
		item := document.Paths.Find(path)
		for method, operation := range item.Operations() {
			if operation.Security == nil || len(*operation.Security) != 1 {
				t.Fatalf("missing authorization for %s %s", method, path)
			}
			if method == http.MethodGet {
				continue
			}
			count := 1
			if path == "/api/v1/server-configurations" {
				count = 2
			}
			if len(operation.Parameters) != count || operation.Parameters[0].Value.Name != dashboardCSRFHeader || !operation.Parameters[0].Value.Required {
				t.Fatal("mutation CSRF contract missing")
			}
			if count == 2 && (operation.Parameters[1].Value.Name != "Idempotency-Key" || operation.Parameters[1].Value.Required) {
				t.Fatal("registration retry contract missing")
			}
		}
	}
}

func TestOpenAPILegacyBrowserMutationContract(t *testing.T) {
	document, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct{ path, method string }{{"/api/v1/setup", "POST"}, {"/api/v1/settings", "PUT"}, {"/api/v1/route-policies", "POST"}, {"/api/v1/route-policies/{serverUUID}", "PUT"}, {"/api/v1/route-policies/{serverUUID}", "DELETE"}} {
		operation := document.Paths.Value(route.path).GetOperation(route.method)
		found := false
		for _, ref := range operation.Parameters {
			if p := ref.Value; p != nil && p.Name == dashboardCSRFHeader {
				found = true
				if p.Required || !strings.Contains(p.Description, "browser") {
					t.Fatal("legacy/browser CSRF distinction lost")
				}
			}
		}
		if !found || operation.Responses.Value("403") == nil {
			t.Fatalf("missing legacy browser security contract: %s %s", route.method, route.path)
		}
	}
}
