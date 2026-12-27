package service

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPaperFileRetention = 24 * time.Hour
	defaultFileCleanupTick    = 1 * time.Hour
)

// DefaultPaperCleanupDirs 只清理用户上传和系统生成的临时论文产物，
// 绝不触碰 templates / workflow_templates / images / avatars 等长期静态资源。
func DefaultPaperCleanupDirs() []string {
	return []string{
		filepath.Join("uploads", "workflow_outputs"),
		filepath.Join("uploads", "workflow_inputs"),
		filepath.Join("uploads", "corrected"),
		filepath.Join("uploads", "papers"),
	}
}

// PaperFileRetentionDuration 读取环境变量 PAPER_FILE_RETENTION_HOURS，默认 24 小时。
func PaperFileRetentionDuration() time.Duration {
	raw := strings.TrimSpace(os.Getenv("PAPER_FILE_RETENTION_HOURS"))
	if raw == "" {
		return defaultPaperFileRetention
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours <= 0 {
		return defaultPaperFileRetention
	}
	return time.Duration(hours) * time.Hour
}

// StartFileCleanupWorker 启动定时文件清理协程（每小时运行一次）。
func StartFileCleanupWorker(ctx context.Context, dirs []string, maxAge time.Duration, interval time.Duration) {
	if len(dirs) == 0 {
		dirs = DefaultPaperCleanupDirs()
	}
	if maxAge <= 0 {
		maxAge = PaperFileRetentionDuration()
	}
	if interval <= 0 {
		interval = defaultFileCleanupTick
	}

	go func() {
		// 启动后延迟 3 分钟跑一次初始扫描，避开服务冷启动峰期。
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Minute):
			runWithPanicRecovery("FILE_CLEANUP", func() {
				if count, err := CleanExpiredFiles(dirs, maxAge, time.Now()); err != nil {
					log.Printf("[FILE_CLEANUP] initial sweep error: %v", err)
				} else if count > 0 {
					log.Printf("[FILE_CLEANUP] initial sweep removed %d expired file(s)", count)
				}
			})
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				runWithPanicRecovery("FILE_CLEANUP", func() {
					if count, err := CleanExpiredFiles(dirs, maxAge, now); err != nil {
						log.Printf("[FILE_CLEANUP] sweep error: %v", err)
					} else if count > 0 {
						log.Printf("[FILE_CLEANUP] sweep removed %d expired file(s)", count)
					}
				})
			}
		}
	}()
}

// CleanExpiredFiles 清理指定目录下修改时间早于 now-maxAge 的文件及由此变空的子目录（不删根目录）。
func CleanExpiredFiles(dirs []string, maxAge time.Duration, now time.Time) (int, error) {
	if maxAge <= 0 {
		return 0, nil
	}
	cutoff := now.Add(-maxAge)
	removed := 0
	var firstErr error

	for _, root := range dirs {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.IsDir() {
			continue
		}

		var subDirs []string
		walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if filepath.Clean(path) != filepath.Clean(root) {
					subDirs = append(subDirs, path)
				}
				return nil
			}
			fi, statErr := d.Info()
			if statErr != nil {
				return nil
			}
			if fi.ModTime().Before(cutoff) {
				if rmErr := os.Remove(path); rmErr == nil {
					removed++
				} else if firstErr == nil {
					firstErr = rmErr
				}
			}
			return nil
		})
		if walkErr != nil && firstErr == nil {
			firstErr = walkErr
		}

		// 逆序删除已空子目录（保留 root 本身）
		for i := len(subDirs) - 1; i >= 0; i-- {
			entries, readErr := os.ReadDir(subDirs[i])
			if readErr == nil && len(entries) == 0 {
				_ = os.Remove(subDirs[i])
			}
		}
	}

	return removed, firstErr
}
