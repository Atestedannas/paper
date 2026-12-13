package database

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/paper-format-checker/backend/internal/model"
)

func TestJSONStringListProducesValidJSONArray(t *testing.T) {
	value := jsonStringList("本科院校", "工程类")
	if !json.Valid([]byte(value)) || value != `["本科院校","工程类"]` {
		t.Fatalf("invalid JSON array: %q", value)
	}
}

func TestBillingAndPaymentModelsIncludeAllRequiredTables(t *testing.T) {
	models := BillingAndPaymentModels()
	gotTypes := make(map[reflect.Type]bool, len(models))
	for _, m := range models {
		gotTypes[reflect.TypeOf(m)] = true
	}

	required := []interface{}{
		&model.ServicePricing{},
		&model.PricingPlan{},
		&model.PaymentSetting{},
		&model.PaymentCertificate{},
		&model.PaymentAuditLog{},
	}
	for _, want := range required {
		wt := reflect.TypeOf(want)
		if !gotTypes[wt] {
			t.Fatalf("BillingAndPaymentModels() missing %v", wt)
		}
	}
}
