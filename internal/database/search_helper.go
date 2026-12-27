package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// IsPostgres 判断当前 GORM 连接是否为 PostgreSQL 方言。
func IsPostgres(db *gorm.DB) bool {
	return db != nil && db.Dialector != nil && strings.EqualFold(db.Dialector.Name(), "postgres")
}

// BuildMultiColSearch 构造跨方言大小写不敏感的多列模糊匹配 SQL 片段与参数列表。
// PostgreSQL 下直接使用 `col ILIKE ?`（不包裹 LOWER/COALESCE，可直接命中 pg_trgm GIN 索引）；
// SQLite 等其他方言下使用 `LOWER(col) LIKE ?` 与小写参数保持大小写不敏感一致性。
func BuildMultiColSearch(db *gorm.DB, columns []string, keyword string) (string, []interface{}) {
	kw := strings.TrimSpace(keyword)
	if kw == "" || len(columns) == 0 {
		return "", nil
	}
	usePG := IsPostgres(db)
	pattern := "%" + kw + "%"
	if !usePG {
		pattern = "%" + strings.ToLower(kw) + "%"
	}
	parts := make([]string, 0, len(columns))
	args := make([]interface{}, 0, len(columns))
	for _, col := range columns {
		c := strings.TrimSpace(col)
		if c == "" {
			continue
		}
		if usePG {
			parts = append(parts, fmt.Sprintf("%s ILIKE ?", c))
		} else {
			parts = append(parts, fmt.Sprintf("LOWER(%s) LIKE ?", c))
		}
		args = append(args, pattern)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}
