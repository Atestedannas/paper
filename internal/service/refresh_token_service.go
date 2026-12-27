package service

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrRefreshTokenNotFound = errors.New("refresh token not found")
	ErrRefreshTokenExpired  = errors.New("refresh token expired")
	ErrRefreshTokenRevoked  = errors.New("refresh token revoked")
	ErrMaxRefreshExceeded   = errors.New("maximum refresh count exceeded")
)

type RefreshTokenService struct {
	db *gorm.DB
}

func NewRefreshTokenService(db *gorm.DB) *RefreshTokenService {
	return &RefreshTokenService{db: db}
}

func (s *RefreshTokenService) CreateRefreshToken(token string, userID uuid.UUID, tokenVersion int64, expiresAt time.Time) (*model.RefreshToken, error) {
	refreshToken := &model.RefreshToken{
		Token:           token,
		UserID:          userID,
		TokenVersion:    tokenVersion,
		RefreshCount:    0,
		ExpiresAt:       expiresAt,
		LastRefreshedAt: time.Now(),
		Revoked:         false,
	}

	if err := s.db.Create(refreshToken).Error; err != nil {
		return nil, err
	}

	return refreshToken, nil
}

func (s *RefreshTokenService) GetRefreshToken(token string) (*model.RefreshToken, error) {
	var refreshToken model.RefreshToken
	err := s.db.Where("token = ?", token).First(&refreshToken).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRefreshTokenNotFound
		}
		return nil, err
	}
	return &refreshToken, nil
}

func (s *RefreshTokenService) ValidateRefreshToken(token string, maxRefreshCount int) (*model.RefreshToken, error) {
	refreshToken, err := s.GetRefreshToken(token)
	if err != nil {
		return nil, err
	}

	if refreshToken.IsExpired() {
		return nil, ErrRefreshTokenExpired
	}

	if refreshToken.IsRevoked() {
		return nil, ErrRefreshTokenRevoked
	}

	// Rotation is bounded by session expiry/revocation, not by a refresh-count
	// cap. Keep the parameter for API compatibility with older callers.
	_ = maxRefreshCount

	return refreshToken, nil
}

func (s *RefreshTokenService) RefreshToken(oldToken string, newToken string, newExpiresAt time.Time, tokenVersion int64, maxRefreshCount int) (*model.RefreshToken, error) {
	// Rotation is bounded by session expiry/revocation, not by a refresh-count
	// cap. Keep the parameter for API compatibility with older callers.
	_ = maxRefreshCount

	var newRefreshToken *model.RefreshToken
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var oldRefreshToken model.RefreshToken
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token = ?", oldToken).
			First(&oldRefreshToken).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrRefreshTokenNotFound
			}
			return err
		}
		if oldRefreshToken.IsExpired() {
			return ErrRefreshTokenExpired
		}
		if oldRefreshToken.IsRevoked() {
			return ErrRefreshTokenRevoked
		}
		if oldRefreshToken.TokenVersion != tokenVersion {
			return ErrRefreshTokenRevoked
		}

		// 再次校验用户当前 token_version，确保会话已被新登录挤掉后旧 refresh token 不可续命。
		var user model.User
		if err := tx.Select("id", "token_version").First(&user, "id = ?", oldRefreshToken.UserID).Error; err == nil {
			if user.TokenVersion != oldRefreshToken.TokenVersion {
				return ErrRefreshTokenRevoked
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		now := time.Now()
		res := tx.Model(&model.RefreshToken{}).
			Where("id = ? AND revoked = ?", oldRefreshToken.ID, false).
			Updates(map[string]interface{}{
				"revoked":        true,
				"revoked_at":     now,
				"revoked_reason": "token refreshed",
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrRefreshTokenRevoked
		}

		newRefreshToken = &model.RefreshToken{
			Token:           newToken,
			UserID:          oldRefreshToken.UserID,
			TokenVersion:    tokenVersion,
			RefreshCount:    oldRefreshToken.RefreshCount + 1,
			ExpiresAt:       newExpiresAt,
			LastRefreshedAt: now,
			Revoked:         false,
		}
		return tx.Create(newRefreshToken).Error
	})
	if err != nil {
		return nil, err
	}
	return newRefreshToken, nil
}

func (s *RefreshTokenService) RevokeRefreshToken(token string, reason string) error {
	now := time.Now()
	res := s.db.Model(&model.RefreshToken{}).
		Where("token = ? AND revoked = ?", token, false).
		Updates(map[string]interface{}{
			"revoked":        true,
			"revoked_at":     now,
			"revoked_reason": reason,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	// 区分记录不存在与已撤销：保持原契约对不存在返回 ErrRefreshTokenNotFound，对已撤销幂等返回 nil。
	var exists int64
	if err := s.db.Model(&model.RefreshToken{}).Where("token = ?", token).Count(&exists).Error; err != nil {
		return err
	}
	if exists == 0 {
		return ErrRefreshTokenNotFound
	}
	return nil
}

func (s *RefreshTokenService) RevokeUserRefreshTokens(userID uuid.UUID, reason string) error {
	now := time.Now()
	return s.db.Model(&model.RefreshToken{}).
		Where("user_id = ? AND revoked = false AND expires_at > ?", userID, now).
		Updates(map[string]interface{}{
			"revoked":        true,
			"revoked_at":     now,
			"revoked_reason": reason,
		}).Error
}

func (s *RefreshTokenService) CleanupExpiredTokens() error {
	return s.db.Where("expires_at <= ?", time.Now()).
		Delete(&model.RefreshToken{}).Error
}

func (s *RefreshTokenService) GetUserRefreshTokens(userID uuid.UUID) ([]model.RefreshToken, error) {
	var tokens []model.RefreshToken
	err := s.db.Where("user_id = ?", userID).
		Order("created_at DESC").
		Find(&tokens).Error
	return tokens, err
}

func (s *RefreshTokenService) GetActiveRefreshTokens(userID uuid.UUID) ([]model.RefreshToken, error) {
	var tokens []model.RefreshToken
	err := s.db.Where("user_id = ? AND revoked = false AND expires_at > ?", userID, time.Now()).
		Order("created_at DESC").
		Find(&tokens).Error
	return tokens, err
}

func (s *RefreshTokenService) StartCleanupTask(ctx context.Context, interval time.Duration) {
	if ctx == nil || interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runWithPanicRecovery("REFRESH_TOKEN_CLEANUP", func() {
					if err := s.CleanupExpiredTokens(); err != nil {
						log.Printf("component=refresh_token_cleanup error=%q", err)
					}
				})
			}
		}
	}()
}
