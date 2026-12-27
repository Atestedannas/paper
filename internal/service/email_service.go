package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxEmailAttachmentBytes = 25 * 1024 * 1024 // QQ 邮箱普通附件上限 25MB
	emailDialTimeout        = 15 * time.Second
)

// EmailSMTPConfig QQ 邮箱 / SMTP 发件配置。
type EmailSMTPConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	FromName string `json:"from_name"`
}

// EmailService 负责通过 QQ 邮箱 SMTP 投递修正后的论文附件。
type EmailService struct {
	settingService SystemSettingService
	sendRaw        func(ctx context.Context, cfg *EmailSMTPConfig, toAddr string, msg []byte) error
}

func NewEmailService() *EmailService {
	svc := &EmailService{
		settingService: GetSystemSettingService(),
	}
	svc.sendRaw = svc.sendSMTPMessage
	return svc
}

// IsEnabled 判断当前邮箱发件配置是否启用且填写完整。
func (s *EmailService) IsEnabled() bool {
	if s == nil || s.settingService == nil {
		return false
	}
	cfg, err := s.settingService.GetRawEmailSettings()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Enabled && strings.TrimSpace(cfg.Host) != "" && cfg.Port > 0 &&
		strings.TrimSpace(cfg.Username) != "" && strings.TrimSpace(cfg.Password) != ""
}

// ValidateRecipientEmail 校验接收邮箱地址并拒绝含 CRLF 注入的输入。
func ValidateRecipientEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("请输入接收邮箱地址")
	}
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", errors.New("邮箱地址包含非法字符")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr == nil || addr.Address == "" || !strings.Contains(addr.Address, "@") {
		return "", errors.New("邮箱格式不正确")
	}
	return addr.Address, nil
}

// SendPaperAttachment 发送修改后的论文 `.docx` 附件到指定邮箱。
func (s *EmailService) SendPaperAttachment(ctx context.Context, toEmail, paperTitle, filePath string) error {
	recipient, err := ValidateRecipientEmail(toEmail)
	if err != nil {
		return err
	}

	cfg, err := s.settingService.GetRawEmailSettings()
	if err != nil {
		return fmt.Errorf("读取邮箱配置失败: %w", err)
	}
	if cfg == nil || !cfg.Enabled {
		return errors.New("后台尚未启用邮箱投递功能")
	}
	if strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "" {
		return errors.New("发件 QQ 邮箱或授权码尚未配置")
	}

	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return errors.New("待发送的论文文件不存在或已被清理")
	}
	if info.Size() > maxEmailAttachmentBytes {
		return fmt.Errorf("论文文件大小超过邮箱附件上限 (%d MB)", maxEmailAttachmentBytes/(1024*1024))
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("读取论文文件失败: %w", err)
	}

	fileName := filepath.Base(filePath)
	if idx := strings.Index(fileName, "_"); idx > 0 && len(fileName[:idx]) == 36 {
		// 去掉存储时的 UUID 前缀，还原人类可读文件名
		fileName = fileName[idx+1:]
	}
	if strings.TrimSpace(paperTitle) != "" {
		ext := filepath.Ext(fileName)
		if ext == "" {
			ext = ".docx"
		}
		cleanTitle := strings.NewReplacer("\r", "", "\n", "", "/", "_", "\\", "_").Replace(strings.TrimSpace(paperTitle))
		if !strings.HasSuffix(strings.ToLower(cleanTitle), strings.ToLower(ext)) {
			fileName = "修正稿_" + cleanTitle + ext
		} else {
			fileName = "修正稿_" + cleanTitle
		}
	}

	subject := fmt.Sprintf("【论文格式修正系统】您的论文修改稿已完成：%s", strings.TrimSuffix(fileName, filepath.Ext(fileName)))
	body := fmt.Sprintf("您好！\r\n\r\n您提交的论文已完成自动格式排版与修正，修正稿已附在本次邮件中（文件名：%s）。\r\n温馨提示：服务器仅临时保留生成文件 24 小时，建议您及时下载保存本邮件附件。\r\n\r\n感谢使用论文格式修改系统！\r\n", fileName)

	mimeBytes := BuildAttachmentMIME(cfg.FromName, cfg.Username, recipient, subject, body, fileName, data)
	return s.sendRaw(ctx, cfg, recipient, mimeBytes)
}

// SendTestEmail 向指定邮箱发送一封配置验证邮件。
func (s *EmailService) SendTestEmail(ctx context.Context, toEmail string) error {
	cfg, err := s.settingService.GetRawEmailSettings()
	if err != nil {
		return fmt.Errorf("读取邮箱配置失败: %w", err)
	}
	if cfg == nil {
		return errors.New("邮箱配置为空")
	}
	if strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "" {
		return errors.New("请先填写发件 QQ 邮箱和授权码")
	}
	target := strings.TrimSpace(toEmail)
	if target == "" {
		target = cfg.Username
	}
	recipient, err := ValidateRecipientEmail(target)
	if err != nil {
		return err
	}

	subject := "【论文格式修正系统】QQ 邮箱 SMTP 发件配置测试"
	body := "恭喜！您的 QQ 邮箱 SMTP 附件投递通道已配置成功，系统可以正常向用户发送论文修改稿附件。\r\n"
	mimeBytes := BuildAttachmentMIME(cfg.FromName, cfg.Username, recipient, subject, body, "", nil)
	return s.sendRaw(ctx, cfg, recipient, mimeBytes)
}

// SendNotificationEmail 发送纯文本通知邮件（用于订单退款、申诉处理结果、客服留言回复）。
func (s *EmailService) SendNotificationEmail(ctx context.Context, toEmail, subject, body string) error {
	recipient, err := ValidateRecipientEmail(toEmail)
	if err != nil {
		return err
	}
	if s == nil || s.settingService == nil {
		return errors.New("邮箱服务未就绪")
	}
	cfg, err := s.settingService.GetRawEmailSettings()
	if err != nil {
		return fmt.Errorf("读取邮箱配置失败: %w", err)
	}
	if cfg == nil || !cfg.Enabled {
		return errors.New("后台尚未启用邮箱投递功能")
	}
	if strings.TrimSpace(cfg.Host) == "" || cfg.Port <= 0 ||
		strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "" {
		return errors.New("邮箱 SMTP 配置不完整")
	}
	cleanSubject := strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(subject))
	mimeBytes := BuildAttachmentMIME(cfg.FromName, cfg.Username, recipient, cleanSubject, body, "", nil)
	return s.sendRaw(ctx, cfg, recipient, mimeBytes)
}

// NotifyUserEmailAsync 在 SMTP 已启用且邮箱有效时异步发送通知邮件，避免阻塞主业务请求。
// 返回 true 表示已排队发送，false 表示跳过（未配置 SMTP 或邮箱无效/占位邮箱）。
func NotifyUserEmailAsync(component, toEmail, subject, body string) bool {
	recipient, err := ValidateRecipientEmail(toEmail)
	if err != nil {
		return false
	}
	if strings.HasSuffix(strings.ToLower(recipient), "@example.com") {
		return false
	}
	svc := NewEmailService()
	if !svc.IsEnabled() {
		return false
	}
	go runWithPanicRecovery(component, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if sendErr := svc.SendNotificationEmail(ctx, recipient, subject, body); sendErr != nil {
			// 只记录错误原因与收件域/组件，避免污染主流程
			fmt.Printf("[%s] send notification email failed to=%s err=%v\n", component, recipient, sendErr)
		}
	})
	return true
}

// BuildAttachmentMIME 构建带可选 `.docx` 附件的标准 MIME 邮件字节流。
func BuildAttachmentMIME(fromName, fromAddr, toAddr, subject, bodyText, fileName string, attachment []byte) []byte {
	var buf bytes.Buffer
	encodedFromName := mime.BEncoding.Encode("utf-8", strings.TrimSpace(fromName))
	if encodedFromName == "" {
		buf.WriteString(fmt.Sprintf("From: <%s>\r\n", fromAddr))
	} else {
		buf.WriteString(fmt.Sprintf("From: %s <%s>\r\n", encodedFromName, fromAddr))
	}
	buf.WriteString(fmt.Sprintf("To: <%s>\r\n", toAddr))
	buf.WriteString(fmt.Sprintf("Subject: %s\r\n", mime.BEncoding.Encode("utf-8", subject)))
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z)))

	if len(attachment) == 0 || strings.TrimSpace(fileName) == "" {
		buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Wrapped(&buf, []byte(bodyText))
		return buf.Bytes()
	}

	boundary := fmt.Sprintf("----=_PaperBoundary_%d", time.Now().UnixNano())
	buf.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", boundary))

	// 正文部分
	buf.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
	buf.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	writeBase64Wrapped(&buf, []byte(bodyText))

	// 附件部分（RFC 2047 B-Encoding 处理中文文件名，确保 QQ 邮箱客户端正常展示）
	encodedFileName := mime.BEncoding.Encode("utf-8", fileName)
	buf.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	buf.WriteString(fmt.Sprintf("Content-Type: application/vnd.openxmlformats-officedocument.wordprocessingml.document; name=\"%s\"\r\n", encodedFileName))
	buf.WriteString("Content-Transfer-Encoding: base64\r\n")
	buf.WriteString(fmt.Sprintf("Content-Disposition: attachment; filename=\"%s\"\r\n\r\n", encodedFileName))
	writeBase64Wrapped(&buf, attachment)

	buf.WriteString(fmt.Sprintf("--%s--\r\n", boundary))
	return buf.Bytes()
}

func writeBase64Wrapped(buf *bytes.Buffer, raw []byte) {
	encoded := base64.StdEncoding.EncodeToString(raw)
	const lineLen = 76
	for i := 0; i < len(encoded); i += lineLen {
		end := i + lineLen
		if end > len(encoded) {
			end = len(encoded)
		}
		buf.WriteString(encoded[i:end])
		buf.WriteString("\r\n")
	}
}

func (s *EmailService) sendSMTPMessage(ctx context.Context, cfg *EmailSMTPConfig, toAddr string, msg []byte) error {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		host = "smtp.qq.com"
	}
	port := cfg.Port
	if port <= 0 {
		port = 465
	}
	addr := fmt.Sprintf("%s:%d", host, port)

	dialer := &net.Dialer{Timeout: emailDialTimeout}
	if ctx == nil {
		ctx = context.Background()
	}

	var client *smtp.Client
	if port == 465 {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		})
		if err != nil {
			return fmt.Errorf("连接 QQ 邮箱 SMTP (TLS) 失败: %w", err)
		}
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
		}
		client = c
	} else {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("连接 SMTP 服务器失败: %w", err)
		}
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				_ = c.Close()
				return fmt.Errorf("SMTP STARTTLS 失败: %w", err)
			}
		}
		client = c
	}
	defer client.Close()

	auth := smtp.PlainAuth("", cfg.Username, cfg.Password, host)
	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("SMTP 邮箱认证失败（请确认发件邮箱和授权码正确）: %w", err)
	}
	if err := client.Mail(cfg.Username); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	if err := client.Rcpt(toAddr); err != nil {
		return fmt.Errorf("SMTP RCPT TO 失败: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}
	if _, err := writer.Write(msg); err != nil {
		_ = writer.Close()
		return fmt.Errorf("写入邮件正文失败: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("提交邮件数据失败: %w", err)
	}
	return client.Quit()
}
