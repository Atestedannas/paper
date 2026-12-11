package service

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openSettingTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE system_settings (
			id integer PRIMARY KEY AUTOINCREMENT, key text UNIQUE, value text,
			description text, is_secret integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE payment_settings (
			id text PRIMARY KEY, provider text UNIQUE NOT NULL, version integer DEFAULT 1,
			enabled integer DEFAULT 0, settings text,
			created_at datetime, updated_at datetime
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

func TestBillingConfigAndFreeDownloadLimit(t *testing.T) {
	db := openSettingTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	svc := &systemSettingService{}

	// 默认新用户免费次数为 1，默认单次下载售价 9.9
	if got := svc.GetFreeDownloadLimit(); got != 1 {
		t.Fatalf("default GetFreeDownloadLimit() = %d, want 1", got)
	}
	cfg, err := svc.GetPaymentConfig()
	if err != nil {
		t.Fatalf("default GetPaymentConfig: %v", err)
	}
	if cfg["is_check_free"] != false || cfg["paper_download"] != 9.9 || cfg["free_download_limit"] != 1 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	// 后台更新为限免关闭、售价 12.5、新用户免费次数 0
	isFree := false
	price := 12.5
	limit := 0
	if err := svc.UpdateBillingConfig(&isFree, &price, &limit, nil, nil); err != nil {
		t.Fatalf("UpdateBillingConfig: %v", err)
	}
	if got := svc.GetFreeDownloadLimit(); got != 0 {
		t.Fatalf("updated GetFreeDownloadLimit() = %d, want 0", got)
	}
	updated, err := svc.GetPaymentConfig()
	if err != nil {
		t.Fatalf("GetPaymentConfig after update: %v", err)
	}
	if updated["paper_download"] != 12.5 || updated["free_download_limit"] != 0 || updated["is_check_free"] != false {
		t.Fatalf("updated config = %+v, want paper_download=12.5, free_download_limit=0, is_check_free=false", updated)
	}

	// 验证同步写入了 free_download_limit 系统设置项
	rawLimit, err := svc.GetSetting(KeyFreeDownloadLimit)
	if err != nil || rawLimit != "0" {
		t.Fatalf("free_download_limit setting = (%q, %v), want (\"0\", nil)", rawLimit, err)
	}
}

func TestDownloadAccessGuardExpiryAndReunlock(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 2)
	guard := NewDownloadAccessGuard(db)

	// 1. 使用 1 次免费额度解锁
	res, err := guard.UnlockWithFreeQuota(context.Background(), job.ID, user.ID)
	if err != nil || !res.Granted || res.Source != model.DownloadSourceFreeQuota || res.ExpiresAt == nil {
		t.Fatalf("UnlockWithFreeQuota = %+v, err=%v", res, err)
	}

	// 2. 30 分钟窗口内只读状态查询不扣费且 unlocked=true
	st, err := guard.GetDownloadStatus(context.Background(), job.ID, user.ID)
	if err != nil || !st.Unlocked || st.FreeQuotaRemaining != 1 {
		t.Fatalf("GetDownloadStatus inside window = %+v, err=%v", st, err)
	}

	// 3. 30 分钟窗口内再次下载保持幂等不扣费
	again, err := guard.Authorize(context.Background(), job.ID, user.ID)
	if err != nil || !again.Granted || !again.Idempotent {
		t.Fatalf("repeat Authorize inside window = %+v, err=%v", again, err)
	}

	// 4. 模拟 30 分钟过期后，同一 job 不再免费放行
	expiredAt := time.Now().Add(-5 * time.Minute)
	if err := db.Model(&model.DownloadGrant{}).Where("job_id = ? AND user_id = ?", job.ID, user.ID).
		Update("expires_at", expiredAt).Error; err != nil {
		t.Fatalf("expire grant: %v", err)
	}
	stAfter, err := guard.GetDownloadStatus(context.Background(), job.ID, user.ID)
	if err != nil || stAfter.Unlocked {
		t.Fatalf("GetDownloadStatus after expiry = %+v, err=%v (want Unlocked=false)", stAfter, err)
	}

	// 5. 过期后重新消耗剩余第 2 次免费额度重新解锁，upsert 刷新 expires_at 不撞唯一索引
	reunlocked, err := guard.UnlockWithFreeQuota(context.Background(), job.ID, user.ID)
	if err != nil || !reunlocked.Granted || reunlocked.Idempotent {
		t.Fatalf("re-unlock after expiry = %+v, err=%v", reunlocked, err)
	}
	var afterUser model.User
	if err := db.First(&afterUser, "id = ?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if afterUser.FreeChecks != 0 {
		t.Fatalf("free_checks = %d, want 0", afterUser.FreeChecks)
	}
}

func TestPromoCodeCustomCodeAndAtomicUnlock(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	promoSvc := NewPromoCodeService(db)
	guard := NewDownloadAccessGuard(db)
	adminID := uuid.New()

	// 1. 生成自定义媒体共享口令：总次数 2 次，每人限 1 次
	codes, plain, err := promoSvc.Generate(context.Background(), adminID, GeneratePromoCodesInput{
		CampaignName: "媒体推广活动",
		CustomCode:   "biye-2026",
		MaxUses:      2,
		PerUserLimit: 1,
	})
	if err != nil || len(plain) != 1 || plain[0] != "BIYE-2026" || codes[0].ServiceType != "paper_download" {
		t.Fatalf("Generate custom code = (%+v, %v, %v)", codes, plain, err)
	}

	// 2. 相同口令重复创建必须被拦截
	if _, _, dupErr := promoSvc.Generate(context.Background(), adminID, GeneratePromoCodesInput{
		CampaignName: "重复测试", CustomCode: "BIYE2026", MaxUses: 5, PerUserLimit: 1,
	}); dupErr == nil {
		t.Fatal("duplicate custom promo code should be rejected")
	}

	// 3. 用户 A 使用无连字符小写口令一步核销解锁
	jobA, userA := seedJobAndUser(t, db, "user", 0)
	resA, err := guard.UnlockWithPromoCode(context.Background(), jobA.ID, userA.ID, "biye2026")
	if err != nil || !resA.Granted || resA.Source != model.DownloadSourcePromo {
		t.Fatalf("userA UnlockWithPromoCode = %+v, err=%v", resA, err)
	}

	// 4. 用户 A 再为新任务用同一个码：触发单用户限次 ErrPromoCodeLimit
	jobA2, _ := seedJobAndUser(t, db, "user", 0)
	jobA2.UserID = userA.ID
	if err := db.Model(&jobA2).Update("user_id", userA.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := guard.UnlockWithPromoCode(context.Background(), jobA2.ID, userA.ID, "BIYE-2026"); err != ErrPromoCodeLimit {
		t.Fatalf("userA reuse err = %v, want ErrPromoCodeLimit", err)
	}

	// 5. 用户 B 使用第 2 次：成功，且总次数用尽
	jobB, userB := seedJobAndUser(t, db, "user", 0)
	resB, err := guard.UnlockWithPromoCode(context.Background(), jobB.ID, userB.ID, "BIYE-2026")
	if err != nil || !resB.Granted {
		t.Fatalf("userB UnlockWithPromoCode = %+v, err=%v", resB, err)
	}

	// 6. 用户 C 再次使用：总次数已满 2/2，自动作废返回 ErrPromoCodeInvalid
	jobC, userC := seedJobAndUser(t, db, "user", 0)
	if _, err := guard.UnlockWithPromoCode(context.Background(), jobC.ID, userC.ID, "BIYE-2026"); err != ErrPromoCodeInvalid {
		t.Fatalf("userC after max_uses err = %v, want ErrPromoCodeInvalid", err)
	}
}

func TestWechatV3SignatureAndCallbackDecrypt(t *testing.T) {
	db := openSettingTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	privKey, err := rsa.GenerateKey(crand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	privPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: func() []byte { b, _ := x509.MarshalPKCS8PrivateKey(privKey); return b }(),
	}))
	pubDER, _ := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	pubPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubDER,
	}))
	apiV3Key := "1234567890abcdef1234567890abcdef" // 32 bytes

	// 写入后台配置并开启微信支付开关
	settingSvc := &systemSettingService{}
	if err := settingSvc.UpdatePaymentProviderSettings("wechat", map[string]interface{}{
		"enabled":             true,
		"app_id":              "wx1234567890",
		"mch_id":              "1900000109",
		"serial_no":           "SERIAL123456",
		"private_key":         privPEM,
		"api_v3_key":          apiV3Key,
		"platform_public_key": pubPEM,
		"notify_url":          "https://api.example.com/api/v1/payment/wechat/callback",
	}); err != nil {
		t.Fatalf("UpdatePaymentProviderSettings: %v", err)
	}

	// 使用 httptest 模拟微信 API v3 Native 下单服务端
	var capturedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code_url":"weixin://wxpay/bizpayurl?pr=mockcode"}`))
	}))
	defer srv.Close()

	v3Svc := NewWechatV3NativeService(&config.Config{})
	v3Svc.baseURL = srv.URL

	if !v3Svc.IsReadyForV3() {
		t.Fatal("expected IsReadyForV3() = true")
	}

	order := &model.Order{OrderNo: "ORD_TEST_V3_001", TotalAmount: 9.9}
	codeURL, err := v3Svc.CreateNativeOrder(order, 9.9)
	if err != nil {
		t.Fatalf("CreateNativeOrder: %v", err)
	}
	if codeURL != "weixin://wxpay/bizpayurl?pr=mockcode" {
		t.Fatalf("codeURL = %q", codeURL)
	}
	if !strings.HasPrefix(capturedAuth, "WECHATPAY2-SHA256-RSA2048 ") || !strings.Contains(capturedAuth, `mchid="1900000109"`) {
		t.Fatalf("unexpected Authorization header: %q", capturedAuth)
	}

	// 构造 AES-256-GCM 回调密文 + RSA-SHA256 回调头验签
	txPlain, _ := json.Marshal(map[string]interface{}{
		"appid":          "wx1234567890",
		"mchid":          "1900000109",
		"out_trade_no":   "ORD_TEST_V3_001",
		"transaction_id": "4200000001",
		"trade_state":    "SUCCESS",
		"amount":         map[string]interface{}{"total": 990, "currency": "CNY"},
	})
	nonce := "nonce1234567" // 12 bytes for GCM
	aad := "transaction"
	block, _ := aes.NewCipher([]byte(apiV3Key))
	gcm, _ := cipher.NewGCM(block)
	ciphertext := gcm.Seal(nil, []byte(nonce), txPlain, []byte(aad))

	envelopeBody, _ := json.Marshal(map[string]interface{}{
		"event_type": "TRANSACTION.SUCCESS",
		"resource": map[string]interface{}{
			"algorithm":       "AEAD_AES_256_GCM",
			"ciphertext":      base64.StdEncoding.EncodeToString(ciphertext),
			"associated_data": aad,
			"nonce":           nonce,
		},
	})

	ts := "1733900000"
	cbNonce := "cbnonce123"
	msg := ts + "\n" + cbNonce + "\n" + string(envelopeBody) + "\n"
	sum := sha256.Sum256([]byte(msg))
	sigBytes, _ := rsa.SignPKCS1v15(crand.Reader, privKey, crypto.SHA256, sum[:])

	headers := http.Header{}
	headers.Set("Wechatpay-Timestamp", ts)
	headers.Set("Wechatpay-Nonce", cbNonce)
	headers.Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(sigBytes))

	parsedTx, err := v3Svc.VerifyAndDecryptCallback(headers, envelopeBody)
	if err != nil {
		t.Fatalf("VerifyAndDecryptCallback: %v", err)
	}
	if parsedTx.OutTradeNo != "ORD_TEST_V3_001" || parsedTx.TransactionID != "4200000001" || parsedTx.Amount.Total != 990 {
		t.Fatalf("unexpected decrypted tx: %+v", parsedTx)
	}
}

func TestQRCodeDataURLGeneration(t *testing.T) {
	dataURL, err := GenerateQRCodeDataURL("weixin://wxpay/bizpayurl?pr=localqr", 256)
	if err != nil {
		t.Fatalf("GenerateQRCodeDataURL: %v", err)
	}
	if !strings.HasPrefix(dataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected QR prefix: %q", dataURL[:minInt(40, len(dataURL))])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, "data:image/png;base64,"))
	if err != nil || len(raw) < 100 || string(raw[1:4]) != "PNG" {
		t.Fatalf("invalid PNG bytes decoded from QR DataURL: len=%d err=%v", len(raw), err)
	}
}

func TestEmailServiceMIMEAttachment(t *testing.T) {
	db := openSettingTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	settingSvc := &systemSettingService{}
	if err := settingSvc.UpdateEmailSettings(map[string]interface{}{
		"enabled":   true,
		"host":      "smtp.qq.com",
		"port":      465,
		"username":  "10001@qq.com",
		"password":  "auth-code-secret-123",
		"from_name": "论文系统",
	}); err != nil {
		t.Fatalf("UpdateEmailSettings: %v", err)
	}

	// 密码留空或传脱敏串时不覆盖原授权码
	if err := settingSvc.UpdateEmailSettings(map[string]interface{}{
		"enabled":  true,
		"password": "auth******-123",
	}); err != nil {
		t.Fatalf("UpdateEmailSettings masked password: %v", err)
	}
	rawCfg, err := settingSvc.GetRawEmailSettings()
	if err != nil || rawCfg.Password != "auth-code-secret-123" {
		t.Fatalf("raw email config password lost: %+v, err=%v", rawCfg, err)
	}

	// 准备临时 docx 文件并测试拦截发送回调
	tmpDir := t.TempDir()
	docxPath := filepath.Join(tmpDir, uuid.New().String()+"_我的毕业论文.docx")
	if err := os.WriteFile(docxPath, []byte("PK-docx-content"), 0644); err != nil {
		t.Fatal(err)
	}

	var capturedTo string
	var capturedMIME string
	emailSvc := NewEmailService()
	emailSvc.sendRaw = func(_ context.Context, _ *EmailSMTPConfig, toAddr string, msg []byte) error {
		capturedTo = toAddr
		capturedMIME = string(msg)
		return nil
	}

	if err := emailSvc.SendPaperAttachment(context.Background(), "student@qq.com", "本科毕业设计", docxPath); err != nil {
		t.Fatalf("SendPaperAttachment: %v", err)
	}
	if capturedTo != "student@qq.com" {
		t.Fatalf("capturedTo = %q, want student@qq.com", capturedTo)
	}
	if !strings.Contains(capturedMIME, "multipart/mixed") || !strings.Contains(capturedMIME, "UEstZG9jeC1jb250ZW50") {
		t.Fatalf("MIME message missing attachment payload: %s", capturedMIME)
	}
	expectedAttachmentName := mime.BEncoding.Encode("utf-8", "修正稿_本科毕业设计.docx")
	if !strings.Contains(capturedMIME, expectedAttachmentName) {
		t.Fatalf("MIME message missing UTF-8 attachment filename %q", expectedAttachmentName)
	}
}

func TestFileCleanupService(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "workflow_outputs")
	templateDir := filepath.Join(root, "workflow_templates")
	subDir := filepath.Join(outputDir, "user-1")
	_ = os.MkdirAll(subDir, 0755)
	_ = os.MkdirAll(templateDir, 0755)

	oldFile := filepath.Join(subDir, "old.docx")
	newFile := filepath.Join(outputDir, "fresh.docx")
	tplFile := filepath.Join(templateDir, "school_tpl.docx")
	for _, p := range []string{oldFile, newFile, tplFile} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	oldTime := now.Add(-26 * time.Hour)
	_ = os.Chtimes(oldFile, oldTime, oldTime)
	_ = os.Chtimes(tplFile, oldTime, oldTime)

	removed, err := CleanExpiredFiles([]string{outputDir}, 24*time.Hour, now)
	if err != nil {
		t.Fatalf("CleanExpiredFiles: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("expired file should have been removed")
	}
	if _, err := os.Stat(subDir); !os.IsNotExist(err) {
		t.Fatal("empty expired subdir should have been cleaned")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("fresh file should remain: %v", err)
	}
	if _, err := os.Stat(tplFile); err != nil {
		t.Fatalf("template directory must never be touched: %v", err)
	}
}

func TestFreeDownloadLimitZeroDisablesLegacyUserFreeChecks(t *testing.T) {
	db := openGuardTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	// 老账号数据库里历史残留 free_checks = 2
	job1, user := seedJobAndUser(t, db, "user", 2)
	guard := NewDownloadAccessGuard(db)
	settingSvc := &systemSettingService{}

	// 1. 后台设为免费 1 次、单次售价 20 元 -> 实时剩余应为 1，而不是老账号的 2
	isFree := false
	price := 20.0
	limit := 1
	if err := settingSvc.UpdateBillingConfig(&isFree, &price, &limit, nil, nil); err != nil {
		t.Fatalf("UpdateBillingConfig(limit=1): %v", err)
	}
	st1, err := guard.GetDownloadStatus(context.Background(), job1.ID, user.ID)
	if err != nil {
		t.Fatalf("GetDownloadStatus: %v", err)
	}
	if st1.FreeQuotaRemaining != 1 {
		t.Fatalf("FreeQuotaRemaining = %d, want 1 (should obey system free_download_limit)", st1.FreeQuotaRemaining)
	}

	// 2. 消费这 1 次免费次数后，实时剩余变为 0
	res1, err := guard.UnlockWithFreeQuota(context.Background(), job1.ID, user.ID)
	if err != nil || !res1.Granted || res1.Source != model.DownloadSourceFreeQuota {
		t.Fatalf("UnlockWithFreeQuota = %+v, err=%v", res1, err)
	}
	paper2 := model.Paper{ID: uuid.New(), UserID: user.ID, Title: "p2", FilePath: "f2.docx", FileName: "f2.docx", FileSize: 1, FileType: "docx"}
	if err := db.Create(&paper2).Error; err != nil {
		t.Fatal(err)
	}
	job2 := model.PaperWorkflowJob{
		ID: uuid.New(), PaperID: paper2.ID, UserID: user.ID, CompiledTemplateID: uuid.New(),
		Status: "verified_pass", Stage: "verified", DownloadPath: "out/f2.docx",
		VerifyResultJSON: "{}", ResultSummaryJSON: "{}",
	}
	if err := db.Create(&job2).Error; err != nil {
		t.Fatal(err)
	}

	// 3. 此时老账号表字段即使仍被改成 1，后台把 free_download_limit 改为 0 后：
	//    必须全站强制返回剩余 0 且禁止免费抵扣！
	_ = db.Model(&model.User{}).Where("id = ?", user.ID).UpdateColumn("free_checks", 1).Error
	zeroLimit := 0
	if err := settingSvc.UpdateBillingConfig(&isFree, &price, &zeroLimit, nil, nil); err != nil {
		t.Fatalf("UpdateBillingConfig(limit=0): %v", err)
	}
	st2, err := guard.GetDownloadStatus(context.Background(), job2.ID, user.ID)
	if err != nil {
		t.Fatalf("GetDownloadStatus(limit=0): %v", err)
	}
	if st2.FreeQuotaRemaining != 0 {
		t.Fatalf("FreeQuotaRemaining with limit=0 = %d, want 0", st2.FreeQuotaRemaining)
	}
	denied, err := guard.Authorize(context.Background(), job2.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize(limit=0): %v", err)
	}
	if denied.Granted {
		t.Fatalf("expected denied when free_download_limit=0, got %+v", denied)
	}

	// 4. 后台改回 limit=2 -> 用过 1 次的用户实时还剩 1 次并可正常解锁
	twoLimit := 2
	if err := settingSvc.UpdateBillingConfig(&isFree, &price, &twoLimit, nil, nil); err != nil {
		t.Fatalf("UpdateBillingConfig(limit=2): %v", err)
	}
	st3, err := guard.GetDownloadStatus(context.Background(), job2.ID, user.ID)
	if err != nil || st3.FreeQuotaRemaining != 1 {
		t.Fatalf("GetDownloadStatus(limit=2) = %+v, err=%v", st3, err)
	}
	res2, err := guard.Authorize(context.Background(), job2.ID, user.ID)
	if err != nil || !res2.Granted || res2.Source != model.DownloadSourceFreeQuota {
		t.Fatalf("Authorize(limit=2) = %+v, err=%v", res2, err)
	}
}

func TestWechatPlaceholderEnvDoesNotEnableChannel(t *testing.T) {
	db := openSettingTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	svc := NewWechatV3NativeService(&config.Config{
		Wechat: config.WechatConfig{
			AppID:     "your_wechat_app_id",
			MchID:     "your_mch_id",
			ApiKey:    "your_api_key_placeholder",
			NotifyURL: "https://example.com/notify",
		},
	})
	if svc.IsReadyForV3() || svc.IsLegacyV2Fallback() {
		t.Fatal("placeholder wechat env config must never enable wechat channel")
	}
}

func TestAlipayPagePayURLSkipsEmptyParams(t *testing.T) {
	privKey, err := rsa.GenerateKey(crand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privDER, _ := x509.MarshalPKCS8PrivateKey(privKey)
	privPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}))

	svc := NewAlipayPagePayService(&config.Config{
		Alipay: config.AlipayConfig{
			AppID:         "2021000123456789",
			AppPrivateKey: privPEM,
			GatewayURL:    "https://openapi.alipay.com/gateway.do",
			SignType:      "RSA2",
			NotifyURL:     "https://api.example.com/api/v1/payment/alipay/callback",
			ReturnURL:     "",
		},
	})
	urlStr, err := svc.CreateTradePagePay(&model.Order{OrderNo: "ORD_PAGE_001"}, 20.0)
	if err != nil {
		t.Fatalf("CreateTradePagePay: %v", err)
	}
	if strings.Contains(urlStr, "return_url=") {
		t.Fatalf("empty return_url must not appear in gateway query string: %s", urlStr)
	}
	if !strings.HasPrefix(urlStr, "https://openapi.alipay.com/gateway.do?") {
		t.Fatalf("unexpected gateway URL: %s", urlStr)
	}
}
