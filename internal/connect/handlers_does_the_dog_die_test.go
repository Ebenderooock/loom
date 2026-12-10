package connect_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ebenderooock/loom/internal/connect"
)

func TestDoesTheDogDieConnectionAPIredactsAndPreservesAPIKey(t *testing.T) {
	svc := testService(t)
	router := connect.Router(svc)

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"name":"Warnings","provider":"doesthedogdie","settings":{"api_key":"secret-key"}}`,
	))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}

	var created struct {
		ID               string         `json:"id"`
		Settings         map[string]any `json:"settings"`
		APIKeyConfigured bool           `json:"api_key_configured"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	assertRedactedDoesTheDogDieKey(t, created.Settings, created.APIKeyConfigured)

	for _, path := range []string{"/", "/" + created.ID} {
		request = httptest.NewRequest(http.MethodGet, path, nil)
		response = httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want %d: %s", path, response.Code, http.StatusOK, response.Body)
		}
		if path == "/" {
			var connections []struct {
				Settings         map[string]any `json:"settings"`
				APIKeyConfigured bool           `json:"api_key_configured"`
			}
			if err := json.NewDecoder(response.Body).Decode(&connections); err != nil {
				t.Fatal(err)
			}
			if len(connections) != 1 {
				t.Fatalf("connection count = %d, want 1", len(connections))
			}
			assertRedactedDoesTheDogDieKey(t, connections[0].Settings, connections[0].APIKeyConfigured)
			continue
		}
		var connection struct {
			Settings         map[string]any `json:"settings"`
			APIKeyConfigured bool           `json:"api_key_configured"`
		}
		if err := json.NewDecoder(response.Body).Decode(&connection); err != nil {
			t.Fatal(err)
		}
		assertRedactedDoesTheDogDieKey(t, connection.Settings, connection.APIKeyConfigured)
	}

	request = httptest.NewRequest(http.MethodPut, "/"+created.ID, strings.NewReader(
		`{"name":"Warnings edited","settings":{}}`,
	))
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	var updated struct {
		Settings         map[string]any `json:"settings"`
		APIKeyConfigured bool           `json:"api_key_configured"`
	}
	if err := json.NewDecoder(response.Body).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	assertRedactedDoesTheDogDieKey(t, updated.Settings, updated.APIKeyConfigured)

	stored, err := svc.GetConnection(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Settings.APIKey != "secret-key" {
		t.Fatalf("stored API key = %q, want original key preserved", stored.Settings.APIKey)
	}
}

func assertRedactedDoesTheDogDieKey(t *testing.T, settings map[string]any, configured bool) {
	t.Helper()
	if _, ok := settings["api_key"]; ok {
		t.Fatal("DoesTheDogDie API key was returned by the connection API")
	}
	if !configured {
		t.Fatal("api_key_configured = false, want true")
	}
}
