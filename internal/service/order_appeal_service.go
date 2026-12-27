package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrOrderAppealNotFound   = errors.New("申诉记录不存在")
	ErrOrderAppealDuplicate  = errors.New("该订单已有正在处理中的申诉，请勿重复提交")
	ErrOrderAppealConcurrent = errors.New("该申诉已由其他管理员处理或已完结，请刷新后重试")
	ErrOrderAppealInvalid    = errors.New("申诉参数不正确")
	ErrOrderNotFound         = errors.New("订单不存在")
)

var allowedAppealReasons = map[string]bool{
	"paid_download_failed": true,
	"paid_not_credited":    true,
	"file_expired":         true,
	"other":                true,
}

var allowedAppealStatuses = map[string]bool{
	"pending":    true,
	"processing": true,
	"resolved":   true,
	"rejected":   true,
}

// CreateOrderAppealInput 用户提交异常订单申诉入参。
type CreateOrderAppealInput struct {
	OrderID     uuid.UUID
	UserID      uuid.UUID
	ReasonType  string
	Description string
	ContactInfo string
}

// HandleOrderAppealInput 管理员处理申诉入参。
type HandleOrderAppealInput struct {
	AppealID              uuid.UUID
	AdminUserID           uuid.UUID
	Status                string
	AdminReply            string
	ReissueDownload       bool
	ResetOrderForReupload bool
	RefundOrder           bool
}

// HandleOrderAppealResult 申诉处理结果摘要。
type HandleOrderAppealResult struct {
	Appeal        *model.OrderAppeal
	Warning       string
	EmailNotified bool
}

// OrderAppealService 订单申诉业务服务。
type OrderAppealService struct {
	db             *gorm.DB
	paymentService PaymentService
}

func NewOrderAppealService(db *gorm.DB) *OrderAppealService {
	if db == nil {
		db = database.DB
	}
	return &OrderAppealService{db: db}
}

func NewOrderAppealServiceWithPayment(db *gorm.DB, paymentSvc PaymentService) *OrderAppealService {
	svc := NewOrderAppealService(db)
	svc.paymentService = paymentSvc
	return svc
}

func (s *OrderAppealService) CreateAppeal(ctx context.Context, input CreateOrderAppealInput) (*model.OrderAppeal, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database unavailable")
	}
	reasonType := strings.TrimSpace(input.ReasonType)
	if reasonType == "" {
		reasonType = "paid_download_failed"
	}
	if !allowedAppealReasons[reasonType] {
		return nil, fmt.Errorf("%w: 不支持的申诉类型", ErrOrderAppealInvalid)
	}
	desc := strings.TrimSpace(input.Description)
	descLen := utf8.RuneCountInString(desc)
	if descLen < 5 || descLen > 1000 {
		return nil, fmt.Errorf("%w: 申诉说明需为 5-1000 个字符", ErrOrderAppealInvalid)
	}
	contact := strings.TrimSpace(input.ContactInfo)
	if utf8.RuneCountInString(contact) > 120 {
		return nil, fmt.Errorf("%w: 联系方式不能超过 120 个字符", ErrOrderAppealInvalid)
	}

	var appeal *model.OrderAppeal
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ? AND user_id = ?", input.OrderID, input.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}

		var activeCount int64
		if err := tx.Model(&model.OrderAppeal{}).
			Where("order_id = ? AND user_id = ? AND status IN ?", order.ID, input.UserID, []string{"pending", "processing"}).
			Count(&activeCount).Error; err != nil {
			return err
		}
		if activeCount > 0 {
			return ErrOrderAppealDuplicate
		}

		var jobID *uuid.UUID
		if order.PaperID != nil && *order.PaperID != uuid.Nil {
			jobID = lookupLatestJobIDForPaper(ctx, tx, *order.PaperID)
		}

		appeal = &model.OrderAppeal{
			ID:          uuid.New(),
			OrderID:     order.ID,
			OrderNo:     order.OrderNo,
			UserID:      input.UserID,
			JobID:       jobID,
			PaperID:     order.PaperID,
			ReasonType:  reasonType,
			Description: desc,
			ContactInfo: contact,
			Status:      "pending",
		}
		if err := tx.Create(appeal).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrOrderAppealDuplicate
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return appeal, nil
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "sqlstate 23505") ||
		strings.Contains(msg, "idx_order_appeals_active_unique")
}

// AppealCursor 表示基于 (created_at, id) 的复合游标。
type AppealCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// ParseAppealCursor 解析 `<unix_nano>_<uuid>` 格式的可选游标字符串。
func ParseAppealCursor(raw string) (*AppealCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.SplitN(raw, "_", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("%w: invalid cursor", ErrOrderAppealInvalid)
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cursor timestamp", ErrOrderAppealInvalid)
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cursor id", ErrOrderAppealInvalid)
	}
	return &AppealCursor{
		CreatedAt: time.Unix(0, nanos).UTC(),
		ID:        id,
	}, nil
}

// FormatAppealCursor 编码游标为 `<unix_nano>_<uuid>`。
func FormatAppealCursor(createdAt time.Time, id uuid.UUID) string {
	return fmt.Sprintf("%d_%s", createdAt.UTC().UnixNano(), id.String())
}

func (s *OrderAppealService) ListUserAppeals(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]model.OrderAppeal, int64, error) {
	items, total, _, err := s.ListUserAppealsWithCursor(ctx, userID, page, pageSize, nil)
	return items, total, err
}

func (s *OrderAppealService) ListUserAppealsWithCursor(ctx context.Context, userID uuid.UUID, page, pageSize int, cursor *AppealCursor) ([]model.OrderAppeal, int64, string, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 50 {
		pageSize = 10
	}
	var total int64
	items := make([]model.OrderAppeal, 0)
	query := s.db.WithContext(ctx).Model(&model.OrderAppeal{}).Where("user_id = ?", userID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, "", err
	}
	listQuery := query.Order("created_at DESC, id DESC")
	if cursor != nil {
		listQuery = listQuery.Where("(created_at < ? OR (created_at = ? AND id < ?))", cursor.CreatedAt, cursor.CreatedAt, cursor.ID).Limit(pageSize)
	} else {
		listQuery = listQuery.Offset((page - 1) * pageSize).Limit(pageSize)
	}
	if err := listQuery.Find(&items).Error; err != nil {
		return nil, 0, "", err
	}
	nextCursor := ""
	if len(items) == pageSize {
		last := items[len(items)-1]
		nextCursor = FormatAppealCursor(last.CreatedAt, last.ID)
	}
	return items, total, nextCursor, nil
}

func (s *OrderAppealService) ListAdminAppeals(ctx context.Context, page, pageSize int, statusFilter, keyword string) ([]model.OrderAppeal, int64, map[string]int64, error) {
	items, total, stats, _, err := s.ListAdminAppealsWithCursor(ctx, page, pageSize, statusFilter, keyword, nil)
	return items, total, stats, err
}

func (s *OrderAppealService) ListAdminAppealsWithCursor(ctx context.Context, page, pageSize int, statusFilter, keyword string, cursor *AppealCursor) ([]model.OrderAppeal, int64, map[string]int64, string, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 10
	}
	st := strings.TrimSpace(statusFilter)
	kw := strings.TrimSpace(keyword)

	// 先查一次状态分组统计；无关键词过滤时直接复用统计结果作为 total，避免重复全表 Count。
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	if err := s.db.WithContext(ctx).Model(&model.OrderAppeal{}).Select("status, COUNT(*) AS count").Group("status").Scan(&rows).Error; err != nil {
		return nil, 0, nil, "", err
	}
	stats := map[string]int64{
		"total":      0,
		"pending":    0,
		"processing": 0,
		"resolved":   0,
		"rejected":   0,
	}
	for _, r := range rows {
		stats["total"] += r.Count
		if _, ok := stats[r.Status]; ok {
			stats[r.Status] = r.Count
		}
	}

	query := s.db.WithContext(ctx).Model(&model.OrderAppeal{})
	if st != "" {
		query = query.Where("order_appeals.status = ?", st)
	}
	if kw != "" {
		searchCols := []string{
			"order_appeals.order_no",
			"order_appeals.description",
			"order_appeals.contact_info",
			"users.username",
			"users.email",
		}
		if cond, args := database.BuildMultiColSearch(s.db, searchCols, kw); cond != "" {
			query = query.Joins("LEFT JOIN users ON users.id = order_appeals.user_id").Where(cond, args...)
		}
	}

	var total int64
	if kw == "" {
		if st == "" {
			total = stats["total"]
		} else {
			total = stats[st]
		}
	} else {
		if err := query.Count(&total).Error; err != nil {
			return nil, 0, nil, "", err
		}
	}

	listQuery := query.
		Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, username, email, full_name")
		}).
		Preload("Order", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, order_no, total_amount, payment_method, payment_status, order_status, service_type, paper_id, used_at, created_at")
		}).
		Order("order_appeals.created_at DESC, order_appeals.id DESC")
	if cursor != nil {
		listQuery = listQuery.Where("(order_appeals.created_at < ? OR (order_appeals.created_at = ? AND order_appeals.id < ?))", cursor.CreatedAt, cursor.CreatedAt, cursor.ID).Limit(pageSize)
	} else {
		listQuery = listQuery.Offset((page - 1) * pageSize).Limit(pageSize)
	}

	items := make([]model.OrderAppeal, 0)
	if err := listQuery.Find(&items).Error; err != nil {
		return nil, 0, nil, "", err
	}
	nextCursor := ""
	if len(items) == pageSize {
		last := items[len(items)-1]
		nextCursor = FormatAppealCursor(last.CreatedAt, last.ID)
	}
	return items, total, stats, nextCursor, nil
}

// HandleAppeal 管理员处理订单申诉（兼容旧签名，返回更新后的申诉与警告信息）。
func (s *OrderAppealService) HandleAppeal(ctx context.Context, input HandleOrderAppealInput) (*model.OrderAppeal, string, error) {
	res, err := s.HandleAppealWithResult(ctx, input)
	if err != nil {
		return nil, res.Warning, err
	}
	return res.Appeal, res.Warning, nil
}

// HandleAppealWithResult 管理员处理订单申诉，支持互斥的补发下载、重置重传权益与原路退款，并在完成后异步邮件通知用户。
func (s *OrderAppealService) HandleAppealWithResult(ctx context.Context, input HandleOrderAppealInput) (HandleOrderAppealResult, error) {
	if s == nil || s.db == nil {
		return HandleOrderAppealResult{}, errors.New("database unavailable")
	}
	status := strings.TrimSpace(input.Status)
	if !allowedAppealStatuses[status] {
		return HandleOrderAppealResult{}, fmt.Errorf("%w: 无效的处理状态", ErrOrderAppealInvalid)
	}
	reply := strings.TrimSpace(input.AdminReply)
	if utf8.RuneCountInString(reply) > 1000 {
		return HandleOrderAppealResult{}, fmt.Errorf("%w: 回复内容不能超过 1000 个字符", ErrOrderAppealInvalid)
	}
	if input.RefundOrder && (input.ReissueDownload || input.ResetOrderForReupload) {
		return HandleOrderAppealResult{}, fmt.Errorf("%w: 原路退款不能与补发下载或重置订单同时执行", ErrOrderAppealInvalid)
	}
	if input.ReissueDownload && input.ResetOrderForReupload {
		return HandleOrderAppealResult{}, fmt.Errorf("%w: 补发下载与重置订单不能同时执行", ErrOrderAppealInvalid)
	}

	var appeal model.OrderAppeal
	now := time.Now()
	reissueWarning := ""
	actionSummary := ""
	hasAction := input.RefundOrder || input.ReissueDownload || input.ResetOrderForReupload

	if input.RefundOrder {
		// 分支 A（涉外部退款网络调用）：事务行锁 + 条件 CAS 占位为 processing，释锁后调支付渠道，失败回滚状态。
		if s.paymentService == nil {
			return HandleOrderAppealResult{}, errors.New("支付退款服务未就绪")
		}
		var prevStatus string
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&appeal, "id = ?", input.AppealID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrOrderAppealNotFound
				}
				return err
			}
			if appeal.Status == "resolved" || appeal.Status == "rejected" || appeal.Status == "processing" {
				return ErrOrderAppealConcurrent
			}
			prevStatus = appeal.Status
			res := tx.Model(&model.OrderAppeal{}).
				Where("id = ? AND status = ?", appeal.ID, prevStatus).
				Updates(map[string]interface{}{
					"status":     "processing",
					"handled_by": input.AdminUserID,
					"updated_at": now,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrOrderAppealConcurrent
			}
			return nil
		}); err != nil {
			return HandleOrderAppealResult{}, err
		}

		if err := s.paymentService.RefundOrderByOrderID(appeal.OrderID, 0); err != nil {
			rollbackRes := s.db.WithContext(ctx).Model(&model.OrderAppeal{}).
				Where("id = ? AND status = ?", appeal.ID, "processing").
				Updates(map[string]interface{}{
					"status":     prevStatus,
					"updated_at": time.Now(),
				})
			if rollbackRes.Error != nil {
				log.Printf("[ORDER_APPEAL] rollback processing status failed appeal=%s order=%s err=%v", appeal.ID, appeal.OrderID, rollbackRes.Error)
			} else if rollbackRes.RowsAffected == 0 {
				log.Printf("[ORDER_APPEAL] rollback processing status missed appeal=%s order=%s prev=%s", appeal.ID, appeal.OrderID, prevStatus)
			}
			return HandleOrderAppealResult{}, fmt.Errorf("原路退款失败: %w", err)
		}

		actionSummary = "已为您发起原路退款，预计 1-3 个工作日退回原支付账户。"
		if reply == "" {
			reply = actionSummary
		}
		finalUpdates := map[string]interface{}{
			"status":      status,
			"admin_reply": reply,
			"handled_by":  input.AdminUserID,
			"handled_at":  time.Now(),
			"updated_at":  time.Now(),
		}
		finalRes := s.db.WithContext(ctx).Model(&model.OrderAppeal{}).
			Where("id = ? AND status = ?", appeal.ID, "processing").
			Updates(finalUpdates)
		if finalRes.Error != nil {
			log.Printf("[ORDER_APPEAL][CRITICAL] refund succeeded but appeal final writeback failed appeal=%s order=%s err=%v", appeal.ID, appeal.OrderID, finalRes.Error)
			return HandleOrderAppealResult{}, fmt.Errorf("退款已成功，但申诉终态回写失败，请人工核对: %w", finalRes.Error)
		}
		if finalRes.RowsAffected == 0 {
			log.Printf("[ORDER_APPEAL][CRITICAL] refund succeeded but appeal final writeback missed appeal=%s order=%s", appeal.ID, appeal.OrderID)
			return HandleOrderAppealResult{}, fmt.Errorf("%w: 退款已成功，但申诉终态写入冲突，请人工核对", ErrOrderAppealConcurrent)
		}
	} else {
		// 分支 B（纯本地操作：仅回复 / 补发下载 / 重置重传权益）：单事务行锁 + 终态防重放 + 状态 CAS。
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&appeal, "id = ?", input.AppealID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrOrderAppealNotFound
				}
				return err
			}
			prevStatus := appeal.Status
			if prevStatus == "processing" || ((prevStatus == "resolved" || prevStatus == "rejected") && hasAction) {
				return ErrOrderAppealConcurrent
			}

			updates := map[string]interface{}{
				"status":      status,
				"admin_reply": reply,
				"handled_by":  input.AdminUserID,
				"handled_at":  now,
				"updated_at":  now,
			}
			switch {
			case input.ResetOrderForReupload:
				if err := NewDownloadAccessGuard(tx).AdminResetOrderForReupload(ctx, appeal.OrderID, appeal.UserID); err != nil {
					reissueWarning = "重置订单重传权益失败：" + err.Error()
				} else {
					updates["reissued_grant_at"] = now
					actionSummary = "已为您重置原订单权益，请重新上传论文生成修正稿后直接免费下载。"
					if reply == "" {
						reply = actionSummary
						updates["admin_reply"] = reply
					}
				}
			case input.ReissueDownload:
				targetJobID := appeal.JobID
				if targetJobID == nil && appeal.PaperID != nil && *appeal.PaperID != uuid.Nil {
					targetJobID = lookupLatestJobIDForPaper(ctx, tx, *appeal.PaperID)
				}
				if targetJobID == nil || *targetJobID == uuid.Nil {
					reissueWarning = "该订单未关联可下载的论文任务，无法自动补发下载权限"
				} else if fileExpired := checkJobDownloadFileExpired(ctx, tx, *targetJobID); fileExpired {
					reissueWarning = "该论文修正稿文件已超过保存期限被清理，无法直接补发下载，可改为「重置原订单权益」或「原路退款」"
				} else {
					orderID := appeal.OrderID
					if _, err := NewDownloadAccessGuard(tx).AdminReissueGrant(ctx, *targetJobID, appeal.UserID, &orderID); err != nil {
						reissueWarning = "补发下载权限失败：" + err.Error()
					} else {
						updates["reissued_grant_at"] = now
						updates["job_id"] = *targetJobID
						actionSummary = "已为您补发 30 分钟下载权限，请前往「我的订单」点击下载修正稿。"
						if reply == "" {
							reply = actionSummary
							updates["admin_reply"] = reply
						}
					}
				}
			}

			res := tx.Model(&model.OrderAppeal{}).
				Where("id = ? AND status = ?", appeal.ID, prevStatus).
				Updates(updates)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrOrderAppealConcurrent
			}
			return nil
		})
		if err != nil {
			return HandleOrderAppealResult{Warning: reissueWarning}, err
		}
	}

	if err := s.db.WithContext(ctx).Preload("User", func(tx *gorm.DB) *gorm.DB {
		return tx.Select("id, username, email, full_name")
	}).First(&appeal, "id = ?", appeal.ID).Error; err != nil {
		return HandleOrderAppealResult{Warning: reissueWarning}, err
	}

	emailNotified := false
	if status == "resolved" || status == "rejected" || reply != "" || actionSummary != "" {
		recipient := ""
		if validated, err := ValidateRecipientEmail(appeal.ContactInfo); err == nil {
			recipient = validated
		} else if validated, err := ValidateRecipientEmail(appeal.User.Email); err == nil {
			recipient = validated
		}
		if recipient != "" {
			statusCN := map[string]string{
				"pending":    "待处理",
				"processing": "处理中",
				"resolved":   "已解决",
				"rejected":   "已驳回",
			}[status]
			if statusCN == "" {
				statusCN = status
			}
			subject := fmt.Sprintf("【论文格式修正系统】您的订单申诉已更新（%s）", appeal.OrderNo)
			body := fmt.Sprintf("您好！\r\n\r\n您提交的订单申诉（订单号：%s）当前状态为：%s。\r\n", appeal.OrderNo, statusCN)
			if actionSummary != "" {
				body += "处理动作：" + actionSummary + "\r\n"
			}
			if reply != "" && reply != actionSummary {
				body += "管理员回复：" + reply + "\r\n"
			}
			body += "\r\n您可登录系统前往「我的订单」查看详情与最新下载状态。\r\n"
			emailNotified = NotifyUserEmailAsync("ORDER_APPEAL_EMAIL", recipient, subject, body)
		}
	}

	return HandleOrderAppealResult{
		Appeal:        &appeal,
		Warning:       reissueWarning,
		EmailNotified: emailNotified,
	}, nil
}

func lookupLatestJobIDForPaper(ctx context.Context, db *gorm.DB, paperID uuid.UUID) *uuid.UUID {
	if db == nil || paperID == uuid.Nil {
		return nil
	}
	if db.Migrator().HasTable(&model.Paper{}) {
		var rawID string
		if err := db.WithContext(ctx).Table("papers").Select("latest_job_id").Where("id = ?", paperID).Scan(&rawID).Error; err == nil && strings.TrimSpace(rawID) != "" {
			if parsed, parseErr := uuid.Parse(strings.TrimSpace(rawID)); parseErr == nil && parsed != uuid.Nil {
				return &parsed
			}
		}
	}
	if db.Migrator().HasTable(&model.PaperWorkflowJob{}) {
		var j model.PaperWorkflowJob
		if err := db.WithContext(ctx).Select("id").Where("paper_id = ?", paperID).Order("created_at DESC").First(&j).Error; err == nil && j.ID != uuid.Nil {
			id := j.ID
			return &id
		}
	}
	return nil
}

func checkJobDownloadFileExpired(ctx context.Context, db *gorm.DB, jobID uuid.UUID) bool {
	if db == nil || jobID == uuid.Nil || !db.Migrator().HasTable(&model.PaperWorkflowJob{}) {
		return false
	}
	var job model.PaperWorkflowJob
	if err := db.WithContext(ctx).Select("download_path").First(&job, "id = ?", jobID).Error; err != nil {
		return true
	}
	p := strings.TrimSpace(job.DownloadPath)
	if p == "" {
		return true
	}
	candidate := filepath.Clean(p)
	if _, err := os.Stat(candidate); err != nil {
		return true
	}
	return false
}
