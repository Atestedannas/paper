package service

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MemberService 会员服务接口
type MemberService interface {
	// 会员等级管理
	GetAllMemberLevels() ([]model.MemberLevel, error)
	GetMemberLevelByID(id uuid.UUID) (*model.MemberLevel, error)
	GetMemberLevelByName(levelName string) (*model.MemberLevel, error)
	CreateMemberLevel(level *model.MemberLevel) error
	UpdateMemberLevel(level *model.MemberLevel) error
	DeleteMemberLevel(id uuid.UUID) error

	// 会员信息管理
	GetMemberByUserID(userID uuid.UUID) (*model.Member, error)
	CreateMember(userID, memberLevelID uuid.UUID) (*model.Member, error)
	UpdateMember(member *model.Member) error
	RenewMember(userID, memberLevelID uuid.UUID) (*model.Member, error)
	CheckMemberStatus(userID uuid.UUID) (bool, error)
	GetMemberRemainingChecks(userID uuid.UUID) (int, error)
}

// memberService 会员服务实现
type memberService struct{}

// NewMemberService 创建会员服务实例
func NewMemberService() MemberService {
	return &memberService{}
}

// GetAllMemberLevels 获取所有会员等级
func (s *memberService) GetAllMemberLevels() ([]model.MemberLevel, error) {
	var levels []model.MemberLevel
	err := database.DB.Where("is_active = ?", true).Order("sort_order ASC").Find(&levels).Error
	return levels, err
}

// GetMemberLevelByID 根据ID获取会员等级
func (s *memberService) GetMemberLevelByID(id uuid.UUID) (*model.MemberLevel, error) {
	var level model.MemberLevel
	if err := database.DB.First(&level, id).Error; err != nil {
		return nil, errors.New("member level not found")
	}
	return &level, nil
}

// GetMemberLevelByName 根据名称获取会员等级
func (s *memberService) GetMemberLevelByName(levelName string) (*model.MemberLevel, error) {
	var level model.MemberLevel
	if err := database.DB.Where("level_name = ?", levelName).First(&level).Error; err != nil {
		return nil, errors.New("member level not found")
	}
	return &level, nil
}

// CreateMemberLevel 创建会员等级
func (s *memberService) CreateMemberLevel(level *model.MemberLevel) error {
	level.CreatedAt = time.Now()
	level.UpdatedAt = time.Now()
	return database.DB.Create(level).Error
}

// UpdateMemberLevel 更新会员等级
func (s *memberService) UpdateMemberLevel(level *model.MemberLevel) error {
	level.UpdatedAt = time.Now()
	return database.DB.Save(level).Error
}

// DeleteMemberLevel 删除会员等级
func (s *memberService) DeleteMemberLevel(id uuid.UUID) error {
	return database.DB.Delete(&model.MemberLevel{}, id).Error
}

// GetMemberByUserID 根据用户ID获取会员信息
func (s *memberService) GetMemberByUserID(userID uuid.UUID) (*model.Member, error) {
	var member model.Member
	if err := database.DB.Preload("MemberLevel").Where("user_id = ?", userID).First(&member).Error; err != nil {
		return nil, errors.New("member not found")
	}
	return &member, nil
}

// CreateMember 创建会员信息
func (s *memberService) CreateMember(userID, memberLevelID uuid.UUID) (*model.Member, error) {
	// 获取会员等级
	level, err := s.GetMemberLevelByID(memberLevelID)
	if err != nil {
		return nil, err
	}

	// 计算有效期
	startDate := time.Now()
	endDate := startDate.AddDate(0, 0, level.DurationDays)

	// 创建会员记录
	member := &model.Member{
		UserID:        userID,
		MemberLevelID: memberLevelID,
		StartDate:     startDate,
		EndDate:       endDate,
		Status:        "active",
		TotalChecks:   0,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// 保存到数据库
	if err := database.DB.Create(member).Error; err != nil {
		return nil, err
	}

	// 加载会员等级信息
	if err := database.DB.Preload("MemberLevel").First(member, member.ID).Error; err != nil {
		return nil, err
	}

	return member, nil
}

// UpdateMember 显式局部更新会员基础字段，绝不覆盖 total_checks。
func (s *memberService) UpdateMember(member *model.Member) error {
	now := time.Now()
	member.UpdatedAt = now
	return database.DB.Model(&model.Member{}).
		Where("id = ?", member.ID).
		Updates(map[string]interface{}{
			"member_level_id": member.MemberLevelID,
			"start_date":      member.StartDate,
			"end_date":        member.EndDate,
			"status":          member.Status,
			"updated_at":      now,
		}).Error
}

// activateOrRenewMemberTx 在给定事务内以行锁安全地开通或续费会员，绝不覆盖 total_checks。
func activateOrRenewMemberTx(tx *gorm.DB, userID, memberLevelID uuid.UUID, allowCreate bool) (*model.Member, error) {
	var level model.MemberLevel
	if err := tx.First(&level, "id = ?", memberLevelID).Error; err != nil {
		return nil, errors.New("member level not found")
	}

	var member model.Member
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ?", userID).
		First(&member).Error
	now := time.Now()
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if !allowCreate {
			return nil, errors.New("member not found")
		}
		member = model.Member{
			UserID:        userID,
			MemberLevelID: memberLevelID,
			StartDate:     now,
			EndDate:       now.AddDate(0, 0, level.DurationDays),
			Status:        "active",
			TotalChecks:   0,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(&member).Error; err != nil {
			return nil, err
		}
		if err := tx.Preload("MemberLevel").First(&member, member.ID).Error; err != nil {
			return nil, err
		}
		return &member, nil
	}

	var newEndDate time.Time
	if member.EndDate.After(now) {
		newEndDate = member.EndDate.AddDate(0, 0, level.DurationDays)
	} else {
		newEndDate = now.AddDate(0, 0, level.DurationDays)
	}

	if err := tx.Model(&model.Member{}).
		Where("id = ?", member.ID).
		Updates(map[string]interface{}{
			"member_level_id": memberLevelID,
			"end_date":        newEndDate,
			"status":          "active",
			"updated_at":      now,
		}).Error; err != nil {
		return nil, err
	}

	if err := tx.Preload("MemberLevel").First(&member, member.ID).Error; err != nil {
		return nil, err
	}
	return &member, nil
}

// RenewMember 续费会员（事务内行锁累加有效期，避免并发丢天数或覆盖 total_checks）。
func (s *memberService) RenewMember(userID, memberLevelID uuid.UUID) (*model.Member, error) {
	var renewed *model.Member
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		m, err := activateOrRenewMemberTx(tx, userID, memberLevelID, false)
		if err != nil {
			return err
		}
		renewed = m
		return nil
	})
	if err != nil {
		return nil, err
	}
	return renewed, nil
}

// CheckMemberStatus 检查会员状态（条件单列更新防并发覆盖已续费状态）。
func (s *memberService) CheckMemberStatus(userID uuid.UUID) (bool, error) {
	member, err := s.GetMemberByUserID(userID)
	if err != nil {
		return false, err
	}

	now := time.Now()
	if member.Status == "active" && member.EndDate.After(now) {
		return true, nil
	}

	if member.EndDate.Before(now) {
		if err := database.DB.Model(&model.Member{}).
			Where("id = ? AND status = ? AND end_date < ?", member.ID, "active", now).
			Updates(map[string]interface{}{
				"status":     "expired",
				"updated_at": now,
			}).Error; err != nil {
			return false, err
		}
	}

	return false, nil
}

// GetMemberRemainingChecks 获取会员剩余检查次数
func (s *memberService) GetMemberRemainingChecks(userID uuid.UUID) (int, error) {
	// 1. 先检查是否是会员
	member, err := s.GetMemberByUserID(userID)
	isMember := err == nil

	// 2. 检查会员状态
	isActive := false
	if isMember {
		isActive, _ = s.CheckMemberStatus(userID)
	}

	// 3. 如果是有效会员，返回会员剩余次数
	if isActive {
		remaining := member.MemberLevel.MaxChecks - member.TotalChecks
		if remaining < 0 {
			remaining = 0
		}
		return remaining, nil
	}

	// 4. 如果不是会员或会员已过期，返回用户免费试用剩余次数
	// 获取用户信息
	userService := NewUserService()
	user, err := userService.GetUserByID(userID)
	if err != nil {
		return 0, err
	}

	return user.FreeChecks, nil
}
