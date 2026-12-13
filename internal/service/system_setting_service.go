package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/utils"
	"gorm.io/gorm"
)

const (
	KeyEncryptionKey     = "security_encryption_key"
	KeyPaymentConfig     = "payment_config"
	KeyEmailSMTPConfig   = "email_smtp_config"
	KeyFreeDownloadLimit = "free_download_limit"
	DefaultDevKey        = "this-is-a-default-32-byte-key-12" // 32 bytes exactly
)

type SystemSettingService interface {
	GetSetting(key string) (string, error)
	GetEncryptionKey() string
	UpdateEncryptionKey(newKey string) error
	GetPaymentConfig() (map[string]interface{}, error)
	UpdatePaymentConfig(isCheckFree *bool, formatCheck, formatFix *float64) error
	UpdateBillingConfig(isCheckFree *bool, paperDownload *float64, freeDownloadLimit *int, formatCheck, formatFix *float64) error
	GetFreeDownloadLimit() int
	GetPaymentProviderSettings(provider string) (map[string]interface{}, error)
	GetRawPaymentProviderSettings(provider string) (map[string]interface{}, bool, bool, error)
	UpdatePaymentProviderSettings(provider string, settings map[string]interface{}) error
	GetEmailSettings() (map[string]interface{}, error)
	GetRawEmailSettings() (*EmailSMTPConfig, error)
	UpdateEmailSettings(settings map[string]interface{}) error
}

type systemSettingService struct {
	keyCache string
	mu       sync.RWMutex
}

var (
	instance *systemSettingService
	once     sync.Once
)

// GetSystemSettingService 单例模式获取服务
func GetSystemSettingService() SystemSettingService {
	once.Do(func() {
		instance = &systemSettingService{}
	})
	return instance
}

func (s *systemSettingService) GetSetting(key string) (string, error) {
	if database.DB == nil {
		return "", errors.New("database is not initialized")
	}
	var setting model.SystemSetting
	if err := database.DB.Where("key = ?", key).First(&setting).Error; err != nil {
		return "", err
	}
	return setting.Value, nil
}

// GetEncryptionKey 获取加密密钥（优先缓存，其次数据库，最后默认值）
func (s *systemSettingService) GetEncryptionKey() string {
	s.mu.RLock()
	if s.keyCache != "" {
		defer s.mu.RUnlock()
		return s.keyCache
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	// 双重检查
	if s.keyCache != "" {
		return s.keyCache
	}

	val, err := s.GetSetting(KeyEncryptionKey)
	if err != nil || val == "" {
		// 数据库无记录，返回默认值
		// 注意：实际生产中，管理员应尽快设置
		return DefaultDevKey
	}

	s.keyCache = val
	return s.keyCache
}

// UpdateEncryptionKey 更新加密密钥（包含重加密逻辑）
func (s *systemSettingService) UpdateEncryptionKey(newKey string) error {
	if len(newKey) != 32 {
		return errors.New("encryption key must be 32 bytes long")
	}

	oldKey := s.GetEncryptionKey()
	if oldKey == newKey {
		return nil
	}

	// 开启事务
	tx := database.DB.Begin()

	// 1. 获取所有 PaymentSetting
	var paymentSettings []model.PaymentSetting
	if err := tx.Find(&paymentSettings).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 2. 重加密 PaymentSetting
	for _, ps := range paymentSettings {
		// 解密
		decrypted, err := utils.Decrypt(ps.Settings, []byte(oldKey))
		if err != nil {
			// 如果解密失败，可能是本身就是明文或者密钥错误，这里选择跳过或报错
			// 为健壮性，记录日志并跳过，或者报错回滚
			// 这里假设数据一致性很重要，报错
			tx.Rollback()
			return fmt.Errorf("failed to decrypt payment setting %s: %w", ps.Provider, err)
		}
		// 加密
		encrypted, err := utils.Encrypt(decrypted, []byte(newKey))
		if err != nil {
			tx.Rollback()
			return err
		}
		// 更新
		if err := tx.Model(&ps).Update("settings", encrypted).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// 3. 获取所有 PaymentCertificate
	var certs []model.PaymentCertificate
	if err := tx.Find(&certs).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 4. 重加密 PaymentCertificate
	for _, cert := range certs {
		decrypted, err := utils.Decrypt(cert.Content, []byte(oldKey))
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to decrypt certificate %s: %w", cert.Fingerprint, err)
		}
		encrypted, err := utils.Encrypt(decrypted, []byte(newKey))
		if err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Model(&cert).Update("content", encrypted).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// 5. 若存在加密的邮箱 SMTP 配置，一并重加密
	var emailSetting model.SystemSetting
	if err := tx.Where("key = ?", KeyEmailSMTPConfig).First(&emailSetting).Error; err == nil && strings.TrimSpace(emailSetting.Value) != "" {
		decrypted, err := utils.Decrypt(emailSetting.Value, []byte(oldKey))
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("failed to decrypt email smtp setting: %w", err)
		}
		encrypted, err := utils.Encrypt(decrypted, []byte(newKey))
		if err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Model(&emailSetting).Update("value", encrypted).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// 6. 更新 SystemSetting
	if err := upsertSystemSetting(tx, KeyEncryptionKey, newKey, "System global encryption key (AES-256)", true); err != nil {
		tx.Rollback()
		return err
	}

	if err := tx.Commit().Error; err != nil {
		return err
	}

	// 更新缓存
	s.mu.Lock()
	s.keyCache = newKey
	s.mu.Unlock()

	return nil
}

// upsertSystemSetting 幂等写入 system_settings，避免零主键 Save 冲突 unique key。
func upsertSystemSetting(db *gorm.DB, key, value, description string, isSecret bool) error {
	var existing model.SystemSetting
	err := db.Where("key = ?", key).First(&existing).Error
	if err == nil {
		updates := map[string]interface{}{
			"value":     value,
			"is_secret": isSecret,
		}
		if description != "" {
			updates["description"] = description
		}
		return db.Model(&existing).Updates(updates).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return db.Create(&model.SystemSetting{
		Key:         key,
		Value:       value,
		Description: description,
		IsSecret:    isSecret,
	}).Error
}

// GetPaymentConfig 获取支付策略配置（收口包含 is_check_free / paper_download / free_download_limit）
func (s *systemSettingService) GetPaymentConfig() (map[string]interface{}, error) {
	config := map[string]interface{}{
		"is_check_free":       false,
		"paper_download":      9.9,
		"free_download_limit": 1,
	}

	if val, err := s.GetSetting(KeyPaymentConfig); err == nil && strings.TrimSpace(val) != "" {
		var stored map[string]interface{}
		if err := json.Unmarshal([]byte(val), &stored); err != nil {
			return nil, err
		}
		for k, v := range stored {
			config[k] = v
		}
	}

	// 若 payment_config 中未显式设置 free_download_limit，回退到独立系统设置项
	if rawLimit, ok := config[KeyFreeDownloadLimit]; !ok || rawLimit == nil {
		config[KeyFreeDownloadLimit] = s.GetFreeDownloadLimit()
	} else if limitVal, ok := parseConfigInt(rawLimit); ok {
		config[KeyFreeDownloadLimit] = limitVal
	} else {
		config[KeyFreeDownloadLimit] = s.GetFreeDownloadLimit()
	}

	return config, nil
}

// GetFreeDownloadLimit 读取新用户免费下载次数（允许设为 0，默认 1）
func (s *systemSettingService) GetFreeDownloadLimit() int {
	if val, err := s.GetSetting(KeyPaymentConfig); err == nil && strings.TrimSpace(val) != "" {
		var stored map[string]interface{}
		if err := json.Unmarshal([]byte(val), &stored); err == nil {
			if raw, exists := stored[KeyFreeDownloadLimit]; exists && raw != nil {
				if parsed, ok := parseConfigInt(raw); ok {
					if parsed < 0 {
						return 0
					}
					return parsed
				}
			}
		}
	}
	if val, err := s.GetSetting(KeyFreeDownloadLimit); err == nil && strings.TrimSpace(val) != "" {
		if parsed, ok := parseConfigInt(val); ok {
			if parsed < 0 {
				return 0
			}
			return parsed
		}
	}
	return 1
}

// UpdatePaymentConfig 更新支付策略配置（兼容旧签名）
func (s *systemSettingService) UpdatePaymentConfig(isCheckFree *bool, formatCheck, formatFix *float64) error {
	return s.UpdateBillingConfig(isCheckFree, nil, nil, formatCheck, formatFix)
}

// UpdateBillingConfig 更新统一计费策略（全站限免、单次下载售价、新用户免费下载次数）
func (s *systemSettingService) UpdateBillingConfig(isCheckFree *bool, paperDownload *float64, freeDownloadLimit *int, formatCheck, formatFix *float64) error {
	if database.DB == nil {
		return errors.New("database is not initialized")
	}

	currentConfig, err := s.GetPaymentConfig()
	if err != nil || currentConfig == nil {
		currentConfig = map[string]interface{}{}
	}

	if isCheckFree != nil {
		currentConfig["is_check_free"] = *isCheckFree
	}
	if paperDownload != nil {
		if *paperDownload < 0 {
			return errors.New("单次下载价格不能小于 0")
		}
		currentConfig["paper_download"] = *paperDownload
	}
	if freeDownloadLimit != nil {
		if *freeDownloadLimit < 0 {
			return errors.New("新用户免费下载次数不能小于 0")
		}
		currentConfig[KeyFreeDownloadLimit] = *freeDownloadLimit
	}
	if formatCheck != nil {
		currentConfig["format_check"] = *formatCheck
	}
	if formatFix != nil {
		currentConfig["format_fix"] = *formatFix
	}

	configJSON, err := json.Marshal(currentConfig)
	if err != nil {
		return err
	}

	return database.DB.Transaction(func(tx *gorm.DB) error {
		if err := upsertSystemSetting(tx, KeyPaymentConfig, string(configJSON), "Global payment strategy configuration", false); err != nil {
			return err
		}
		if freeDownloadLimit != nil {
			if err := upsertSystemSetting(tx, KeyFreeDownloadLimit, strconv.Itoa(*freeDownloadLimit), "免费用户下载次数限制", false); err != nil {
				return err
			}
		}
		return nil
	})
}

func paymentSensitiveFields() []string {
	return []string{"private_key", "api_key", "api_v3_key", "alipay_public_key", "platform_public_key"}
}

func isMaskedSecretValue(v string) bool {
	return strings.Contains(v, "******")
}

func maskSecretValue(val string) string {
	if val == "" {
		return ""
	}
	if len(val) > 8 {
		return val[:4] + "******" + val[len(val)-4:]
	}
	return "******"
}

// GetRawPaymentProviderSettings 获取指定渠道的明文支付配置与启用状态
func (s *systemSettingService) GetRawPaymentProviderSettings(provider string) (map[string]interface{}, bool, bool, error) {
	if database.DB == nil {
		return nil, false, false, nil
	}
	var ps model.PaymentSetting
	if err := database.DB.Where("provider = ?", provider).First(&ps).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, false, nil
		}
		return nil, false, false, err
	}

	settings := make(map[string]interface{})
	if strings.TrimSpace(ps.Settings) != "" {
		key := s.GetEncryptionKey()
		decryptedJSON, err := utils.Decrypt(ps.Settings, []byte(key))
		if err != nil {
			return nil, ps.Enabled, true, fmt.Errorf("failed to decrypt settings: %w", err)
		}
		if err := json.Unmarshal([]byte(decryptedJSON), &settings); err != nil {
			return nil, ps.Enabled, true, fmt.Errorf("failed to unmarshal settings: %w", err)
		}
	}
	return settings, ps.Enabled, true, nil
}

// GetPaymentProviderSettings 获取指定渠道的脱敏支付配置（含启用开关和已配状态标记）
func (s *systemSettingService) GetPaymentProviderSettings(provider string) (map[string]interface{}, error) {
	raw, enabled, exists, err := s.GetRawPaymentProviderSettings(provider)
	if err != nil {
		return nil, err
	}
	if !exists || raw == nil {
		return map[string]interface{}{
			"enabled":                 false,
			"has_private_key":         false,
			"has_alipay_public_key":   false,
			"has_api_key":             false,
			"has_api_v3_key":          false,
			"has_platform_public_key": false,
		}, nil
	}

	result := make(map[string]interface{}, len(raw)+6)
	for k, v := range raw {
		result[k] = v
	}
	result["enabled"] = enabled

	for _, field := range paymentSensitiveFields() {
		val, _ := raw[field].(string)
		result["has_"+field] = strings.TrimSpace(val) != ""
		if strings.TrimSpace(val) != "" {
			result[field] = maskSecretValue(val)
		}
	}

	return result, nil
}

// UpdatePaymentProviderSettings 更新指定渠道的支付配置（支持启用开关和留空保留原密钥）
func (s *systemSettingService) UpdatePaymentProviderSettings(provider string, settings map[string]interface{}) error {
	if database.DB == nil {
		return errors.New("database is not initialized")
	}

	var ps model.PaymentSetting
	exists := true
	if err := database.DB.Where("provider = ?", provider).First(&ps).Error; err != nil {
		exists = false
	}

	var currentSettings map[string]interface{}
	key := s.GetEncryptionKey()

	if exists && strings.TrimSpace(ps.Settings) != "" {
		decryptedJSON, err := utils.Decrypt(ps.Settings, []byte(key))
		if err == nil {
			_ = json.Unmarshal([]byte(decryptedJSON), &currentSettings)
		}
	}
	if currentSettings == nil {
		currentSettings = make(map[string]interface{})
	}

	enabledVal := false
	hasEnabledInput := false
	if rawEnabled, ok := settings["enabled"]; ok {
		if b, ok := parseConfigBool(rawEnabled); ok {
			enabledVal = b
			hasEnabledInput = true
		}
	}

	for k, v := range settings {
		if k == "enabled" || strings.HasPrefix(k, "has_") {
			continue
		}
		strVal, ok := v.(string)
		if ok {
			trimmed := strings.TrimSpace(strVal)
			if trimmed == "" || isMaskedSecretValue(trimmed) {
				continue
			}
			currentSettings[k] = trimmed
			continue
		}
		currentSettings[k] = v
	}

	settingsJSON, err := json.Marshal(currentSettings)
	if err != nil {
		return err
	}

	encryptedSettings, err := utils.Encrypt(string(settingsJSON), []byte(key))
	if err != nil {
		return err
	}

	if exists {
		ps.Settings = encryptedSettings
		if hasEnabledInput {
			ps.Enabled = enabledVal
		}
		ps.Version++
		return database.DB.Save(&ps).Error
	}

	newPs := model.PaymentSetting{
		Provider: provider,
		Version:  1,
		Enabled:  enabledVal,
		Settings: encryptedSettings,
	}
	if !hasEnabledInput {
		newPs.Enabled = true
	}
	return database.DB.Create(&newPs).Error
}

func parseSMTPFromEnv(raw string) (address, fromName string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	if parsed, err := mail.ParseAddress(trimmed); err == nil && parsed != nil {
		return strings.TrimSpace(parsed.Address), strings.TrimSpace(parsed.Name)
	}
	if start := strings.LastIndex(trimmed, "<"); start >= 0 {
		if end := strings.Index(trimmed[start:], ">"); end > 1 {
			addr := strings.TrimSpace(trimmed[start+1 : start+end])
			name := strings.TrimSpace(strings.Trim(trimmed[:start], `"' `))
			if strings.Contains(addr, "@") {
				return addr, name
			}
		}
	}
	if strings.Contains(trimmed, "@") && !strings.ContainsAny(trimmed, " \t<>") {
		return trimmed, ""
	}
	return "", trimmed
}

// GetRawEmailSettings 读取邮箱 SMTP 配置（优先读库解密，缺失字段回退环境变量）。
func (s *systemSettingService) GetRawEmailSettings() (*EmailSMTPConfig, error) {
	fromAddr, fromName := parseSMTPFromEnv(os.Getenv("SMTP_FROM"))
	cfg := &EmailSMTPConfig{
		Host:     firstNonEmpty(os.Getenv("SMTP_HOST"), "smtp.qq.com"),
		Port:     465,
		Username: firstNonEmpty(os.Getenv("SMTP_USER"), os.Getenv("SMTP_USERNAME"), fromAddr),
		Password: firstNonEmpty(os.Getenv("SMTP_PASS"), os.Getenv("SMTP_PASSWORD")),
		FromName: firstNonEmpty(os.Getenv("SMTP_FROM_NAME"), fromName, "论文格式修改系统"),
	}
	if p, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SMTP_PORT"))); err == nil && p > 0 {
		cfg.Port = p
	}
	if envEnabled, ok := parseConfigBool(os.Getenv("SMTP_ENABLED")); ok {
		cfg.Enabled = envEnabled
	} else if cfg.Username != "" && cfg.Password != "" {
		cfg.Enabled = true
	}

	raw, err := s.GetSetting(KeyEmailSMTPConfig)
	if err != nil || strings.TrimSpace(raw) == "" {
		return cfg, nil
	}
	key := s.GetEncryptionKey()
	decryptedJSON, err := utils.Decrypt(raw, []byte(key))
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt email settings: %w", err)
	}
	var stored map[string]interface{}
	if err := json.Unmarshal([]byte(decryptedJSON), &stored); err != nil {
		return nil, fmt.Errorf("failed to unmarshal email settings: %w", err)
	}
	if b, ok := parseConfigBool(stored["enabled"]); ok {
		cfg.Enabled = b
	}
	if host, _ := stored["host"].(string); strings.TrimSpace(host) != "" {
		cfg.Host = strings.TrimSpace(host)
	}
	if port, ok := parseConfigInt(stored["port"]); ok && port > 0 {
		cfg.Port = port
	}
	if username, _ := stored["username"].(string); strings.TrimSpace(username) != "" {
		cfg.Username = strings.TrimSpace(username)
	}
	if password, _ := stored["password"].(string); strings.TrimSpace(password) != "" {
		cfg.Password = strings.TrimSpace(password)
	}
	if fromName, _ := stored["from_name"].(string); strings.TrimSpace(fromName) != "" {
		cfg.FromName = strings.TrimSpace(fromName)
	}
	return cfg, nil
}

// GetEmailSettings 返回后台展示用的脱敏邮箱配置。
func (s *systemSettingService) GetEmailSettings() (map[string]interface{}, error) {
	cfg, err := s.GetRawEmailSettings()
	if err != nil {
		return nil, err
	}
	hasPassword := strings.TrimSpace(cfg.Password) != ""
	maskedPassword := ""
	if hasPassword {
		maskedPassword = maskSecretValue(cfg.Password)
	}
	return map[string]interface{}{
		"enabled":      cfg.Enabled,
		"host":         cfg.Host,
		"port":         cfg.Port,
		"username":     cfg.Username,
		"password":     maskedPassword,
		"has_password": hasPassword,
		"from_name":    cfg.FromName,
	}, nil
}

// UpdateEmailSettings 更新并加密保存 QQ 邮箱 SMTP 配置（授权码留空时保留已有值）。
func (s *systemSettingService) UpdateEmailSettings(settings map[string]interface{}) error {
	if database.DB == nil {
		return errors.New("database is not initialized")
	}
	current, err := s.GetRawEmailSettings()
	if err != nil || current == nil {
		current = &EmailSMTPConfig{Host: "smtp.qq.com", Port: 465, FromName: "论文格式修改系统"}
	}

	if b, ok := parseConfigBool(settings["enabled"]); ok {
		current.Enabled = b
	}
	if host, ok := settings["host"].(string); ok && strings.TrimSpace(host) != "" {
		current.Host = strings.TrimSpace(host)
	}
	if port, ok := parseConfigInt(settings["port"]); ok && port > 0 && port <= 65535 {
		current.Port = port
	}
	if username, ok := settings["username"].(string); ok {
		current.Username = strings.TrimSpace(username)
	}
	if password, ok := settings["password"].(string); ok {
		trimmed := strings.TrimSpace(password)
		if trimmed != "" && !isMaskedSecretValue(trimmed) {
			current.Password = trimmed
		}
	}
	if fromName, ok := settings["from_name"].(string); ok && strings.TrimSpace(fromName) != "" {
		current.FromName = strings.TrimSpace(fromName)
	}

	if strings.TrimSpace(current.Host) == "" {
		current.Host = "smtp.qq.com"
	}
	if current.Port <= 0 {
		current.Port = 465
	}
	if strings.TrimSpace(current.FromName) == "" {
		current.FromName = "论文格式修改系统"
	}

	payloadJSON, err := json.Marshal(current)
	if err != nil {
		return err
	}
	encrypted, err := utils.Encrypt(string(payloadJSON), []byte(s.GetEncryptionKey()))
	if err != nil {
		return err
	}
	return upsertSystemSetting(database.DB, KeyEmailSMTPConfig, encrypted, "QQ邮箱 SMTP 发件配置", true)
}

func parseConfigInt(raw interface{}) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case float32:
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		return int(i), err == nil
	case string:
		trimmed := strings.Trim(strings.TrimSpace(v), `"`)
		if trimmed == "" {
			return 0, false
		}
		i, err := strconv.Atoi(trimmed)
		return i, err == nil
	default:
		return 0, false
	}
}

func parseConfigBool(raw interface{}) (bool, bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		trimmed := strings.ToLower(strings.TrimSpace(v))
		if trimmed == "" {
			return false, false
		}
		b, err := strconv.ParseBool(trimmed)
		return b, err == nil
	default:
		return false, false
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
