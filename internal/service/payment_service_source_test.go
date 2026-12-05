package service

import (
	"os"
	"strings"
	"testing"
)

func TestAlipayAutoPrefersPrecreate(t *testing.T) {
	source, err := os.ReadFile("payment_service.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), `s.generateAlipayPaymentParams(payment, order, "precreate")`) {
		t.Fatal("alipay auto must prefer precreate for scan QR payment")
	}
}
