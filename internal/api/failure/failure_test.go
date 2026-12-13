package failure

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"putra-trade/internal/errs"
)

func TestDetailsClassified(t *testing.T) {
	err := fmt.Errorf("get prediction: %w: %w", errs.NotFound("prediction not found"), errors.New("pgx: no rows in result set"))
	status, detail := Details(err)
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
	if detail.Code != "NOT_FOUND" || detail.Message != "prediction not found" {
		t.Fatalf("detail = %+v, want NOT_FOUND / prediction not found", detail)
	}
}

func TestDetailsUnclassifiedIsGeneric500(t *testing.T) {
	status, detail := Details(errors.New("super secret driver detail"))
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", status)
	}
	if detail.Code != "INTERNAL_ERROR" || detail.Message != "internal server error" {
		t.Fatalf("detail = %+v, want generic INTERNAL_ERROR (raw cause must never leak)", detail)
	}
}

func TestDetailsNilIsGeneric500(t *testing.T) {
	status, detail := Details(nil)
	if status != http.StatusInternalServerError || detail.Code != "INTERNAL_ERROR" {
		t.Fatalf("got %d %+v, want generic 500", status, detail)
	}
}
