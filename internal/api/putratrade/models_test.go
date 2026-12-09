package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/auth"
	"putra-trade/internal/store"
)

type fakeModelManager struct {
	models         []store.MLModel
	model          store.MLModel
	features       []store.ModelFeature
	activeModel    store.MLModel
	activeFeatures []store.ModelFeature
	synced         []store.MLModel
	activated      store.MLModel
	err            error
}

func (f fakeModelManager) ListModels(context.Context) ([]store.MLModel, error) {
	return f.models, f.err
}

func (f fakeModelManager) Model(context.Context, uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	return f.model, f.features, f.err
}

func (f fakeModelManager) SyncFromMLServer(context.Context) ([]store.MLModel, error) {
	return f.synced, f.err
}

func (f fakeModelManager) ActivateModel(context.Context, uuid.UUID) (store.MLModel, error) {
	return f.activated, f.err
}

func (f fakeModelManager) ActiveModelForTicker(context.Context, string) (store.MLModel, []store.ModelFeature, error) {
	return f.activeModel, f.activeFeatures, f.err
}

type fakeAuthManager struct {
	user store.User
	err  error
}

func (f fakeAuthManager) Register(context.Context, auth.RegisterInput) (auth.AuthResult, error) {
	return auth.AuthResult{}, f.err
}

func (f fakeAuthManager) Login(context.Context, auth.LoginInput) (auth.AuthResult, error) {
	return auth.AuthResult{}, f.err
}

func (f fakeAuthManager) Me(context.Context, uuid.UUID) (store.User, error) {
	return f.user, f.err
}

func (f fakeAuthManager) ValidateToken(context.Context, string) (uuid.UUID, error) {
	return uuid.Nil, f.err
}

func TestModelHandlerListNormalizesEmptyCollections(t *testing.T) {
	handler := newModelHandler(fakeModelManager{models: []store.MLModel{{
		ID:           uuid.New(),
		Name:         "maybank_xgb",
		Version:      "1.0.0",
		HorizonDays:  5,
		RegisteredAt: time.Now(),
	}}})

	rec := httptest.NewRecorder()
	handler.List(rec, httptest.NewRequest(http.MethodGet, "/api/v1/models", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body struct {
		Data struct {
			Items []modelResponse `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Data.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(body.Data.Items))
	}
	item := body.Data.Items[0]
	if item.Classes == nil || item.Features == nil || item.TrainingInfo == nil || item.TargetDefinition == nil {
		t.Errorf("nil collections must normalize to empty: %+v", item)
	}
}

func TestModelHandlerGetIncludesFeatures(t *testing.T) {
	id := uuid.New()
	handler := newModelHandler(fakeModelManager{
		model: store.MLModel{ID: id, Name: "maybank_xgb", Version: "1.0.0", Status: "active"},
		features: []store.ModelFeature{{
			ModelID:     id,
			FeatureKey:  "rsi_14",
			Ordinal:     1,
			DisplayName: "RSI (14)",
			Category:    "momentum",
			Formula:     "Wilder's RSI",
		}},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/models/"+id.String(), nil)
	req.SetPathValue("id", id.String())
	rec := httptest.NewRecorder()
	handler.Get(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body struct {
		Data modelResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Data.Features) != 1 || body.Data.Features[0].Formula == "" {
		t.Errorf("features = %+v", body.Data.Features)
	}
}

func TestModelHandlerRejectsInvalidID(t *testing.T) {
	handler := newModelHandler(fakeModelManager{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/models/not-a-uuid", nil)
	req.SetPathValue("id", "not-a-uuid")
	rec := httptest.NewRecorder()
	handler.Get(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestModelHandlerRejectsBenchmarkTicker(t *testing.T) {
	handler := newModelHandler(fakeModelManager{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/instruments/%5EKLSE/model", nil)
	req.SetPathValue("ticker", "^KLSE")
	rec := httptest.NewRecorder()
	handler.ActiveForTicker(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAdminOnly(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Run("rejects non-admin", func(t *testing.T) {
		handler := AdminOnly(fakeAuthManager{user: store.User{Role: "user"}})(next)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/models/sync", nil)
		req = req.WithContext(WithUser(req.Context(), uuid.New()))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("allows admin", func(t *testing.T) {
		handler := AdminOnly(fakeAuthManager{user: store.User{Role: "admin"}})(next)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/models/sync", nil)
		req = req.WithContext(WithUser(req.Context(), uuid.New()))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
	})
}
