package service

import (
	"sync"
	"testing"

	"github.com/paper-format-checker/backend/internal/config"
)

func TestWechatCallbackRequiresValidSignature(t *testing.T) {
	cfg := &config.Config{Wechat: config.WechatConfig{AppID: "app", MchID: "merchant", ApiKey: "secret"}}
	service := NewPaymentService(cfg).(*paymentService)
	params := map[string]interface{}{
		"appid": "app", "mch_id": "merchant", "out_trade_no": "order", "total_fee": "100",
	}
	signable := map[string]string{"appid": "app", "mch_id": "merchant", "out_trade_no": "order", "total_fee": "100"}
	params["sign"] = service.wechatNativeService.GenerateSign(signable)
	if err := service.verifyWeChatSign(params); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	params["total_fee"] = "101"
	if err := service.verifyWeChatSign(params); err == nil {
		t.Fatal("tampered callback signature was accepted")
	}
}

func TestGenerateOrderNoIsUniqueUnderConcurrency(t *testing.T) {
	const count = 1000
	values := make(chan string, count)
	var wait sync.WaitGroup
	for index := 0; index < count; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			values <- generateOrderNo()
		}()
	}
	wait.Wait()
	close(values)
	seen := make(map[string]bool, count)
	for value := range values {
		if seen[value] {
			t.Fatalf("duplicate order number: %s", value)
		}
		seen[value] = true
	}
}

func TestParseWechatCallbackXMLRejectsJSONAndDirectives(t *testing.T) {
	if _, err := parseWechatCallbackXML([]byte(`{"result_code":"SUCCESS"}`)); err == nil {
		t.Fatal("JSON callback must not be accepted as WeChat XML")
	}
	if _, err := parseWechatCallbackXML([]byte(`<!DOCTYPE xml><xml><result_code>SUCCESS</result_code></xml>`)); err == nil {
		t.Fatal("XML directive must be rejected")
	}
	values, err := parseWechatCallbackXML([]byte(`<xml><result_code><![CDATA[SUCCESS]]></result_code><total_fee>100</total_fee></xml>`))
	if err != nil {
		t.Fatal(err)
	}
	if values["result_code"] != "SUCCESS" || values["total_fee"] != "100" {
		t.Fatalf("unexpected parsed values: %#v", values)
	}
}

func TestOrderStatusTransitionsRejectTerminalRollback(t *testing.T) {
	if !validOrderTransition("created", "completed", "pending", "paid") {
		t.Fatal("valid payment completion transition rejected")
	}
	if validOrderTransition("completed", "cancelled", "paid", "cancelled") {
		t.Fatal("completed order must not transition back to cancelled")
	}
}
