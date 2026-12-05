package service

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/model"
)

type alipayTradeTestTransport struct {
	request *http.Request
}

func (tr *alipayTradeTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	tr.request = request
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(`{"alipay_trade_precreate_response":{"code":"10000","qr_code":"https://provider.example.test/qr"}}`))}, nil
}

func TestAlipayTradeCreationRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config config.AlipayConfig
	}{
		{"missing merchant", config.AlipayConfig{}},
		{"missing app ID", config.AlipayConfig{AppPrivateKey: strings.Repeat("invalid-key", 10)}},
		{"missing private key", config.AlipayConfig{AppID: "test-app"}},
		{"invalid private key", config.AlipayConfig{AppID: "test-app", AppPrivateKey: strings.Repeat("invalid-key", 10)}},
		{"invalid sandbox key", config.AlipayConfig{SandboxEnabled: true, SandboxAppID: "test-sandbox", SandboxAppPrivateKey: strings.Repeat("invalid-key", 10)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &alipayTradeTestTransport{}
			svc := NewAlipayPagePayService(&config.Config{Alipay: tc.config})
			svc.httpClient = &http.Client{Transport: transport}
			for name, create := range map[string]func(*model.Order, float64) (string, error){
				"page": svc.CreateTradePagePay, "wap": svc.CreateTradeWapPay, "precreate": svc.CreateTradePrecreate,
			} {
				t.Run(name, func(t *testing.T) {
					result, err := create(&model.Order{OrderNo: "test-order"}, 9.9)
					if err == nil || result != "" {
						t.Errorf("%s(%s) = (%q, %v), want empty result and error", name, tc.name, result, err)
					}
					if transport.request != nil {
						t.Errorf("%s(%s) requested provider, want rejection before transport", name, tc.name)
					}
				})
			}
			paymentService := &paymentService{alipayPagePayService: svc}
			params, err := paymentService.generateAlipayPaymentParams(nil, &model.Order{OrderNo: "test-order"}, "auto")
			if err == nil || params != nil {
				t.Errorf("generateAlipayPaymentParams(auto, %s) = (%v, %v), want nil parameters and error", tc.name, params, err)
			}
		})
	}
}

func TestAlipayTradeCreationKeepsSignedConfiguredModes(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test RSA key: %v", err)
	}
	rawKey := base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(key))
	for _, sandbox := range []bool{false, true} {
		cfg := &config.Config{Alipay: config.AlipayConfig{
			AppID: "production-test", AppPrivateKey: rawKey, GatewayURL: "https://production.example.test/gateway.do",
			NotifyURL: "https://merchant.example.test/notify", ReturnURL: "https://merchant.example.test/return",
			SandboxEnabled: sandbox, SandboxAppID: "sandbox-test", SandboxAppPrivateKey: rawKey,
			SandboxGatewayURL: "https://sandbox.example.test/gateway.do", SignType: "RSA2",
		}}
		svc := NewAlipayPagePayService(cfg)
		for name, create := range map[string]func(*model.Order, float64) (string, error){
			"page": svc.CreateTradePagePay, "wap": svc.CreateTradeWapPay, "precreate": svc.CreateTradePrecreate,
		} {
			t.Run(name+map[bool]string{false: "/production", true: "/sandbox"}[sandbox], func(t *testing.T) {
				transport := &alipayTradeTestTransport{}
				svc.httpClient = &http.Client{Transport: transport}
				result, err := create(&model.Order{OrderNo: "test-order"}, 9.9)
				if err != nil {
					t.Fatalf("%s(sandbox=%t) error = %v, want nil", name, sandbox, err)
				}
				parsed, err := url.Parse(result)
				if err != nil {
					t.Fatalf("%s(sandbox=%t) URL error = %v, want nil", name, sandbox, err)
				}
				if name == "precreate" {
					if result != "https://provider.example.test/qr" || transport.request == nil {
						t.Fatalf("precreate(sandbox=%t) = %q, want provider QR from transport", sandbox, result)
					}
					parsed = transport.request.URL
				}
				params := parsed.Query()
				if got := params.Get("app_id"); got != svc.effectiveAppID() {
					t.Errorf("%s(sandbox=%t) app_id = %q, want %q", name, sandbox, got, svc.effectiveAppID())
				}
				if got := parsed.Scheme + "://" + parsed.Host + parsed.Path; got != svc.GetGatewayURL() {
					t.Errorf("%s(sandbox=%t) gateway = %q, want %q", name, sandbox, got, svc.GetGatewayURL())
				}
				signature, err := base64.StdEncoding.DecodeString(params.Get("sign"))
				if err != nil {
					t.Fatalf("%s(sandbox=%t) signature error = %v, want nil", name, sandbox, err)
				}
				digest := sha256.Sum256([]byte(alipayTestSignContent(params, "sign")))
				if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], signature); err != nil {
					t.Errorf("%s(sandbox=%t) signature verification = %v, want nil", name, sandbox, err)
				}
			})
		}
	}
}
