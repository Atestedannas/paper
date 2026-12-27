package main

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
)

// publicUploadSubdirs 仅白名单暴露公开静态资源子目录（如二维码/客服图片、用户头像），
// 禁止暴露 uploads 根目录及学生原稿、修正稿、预览 PDF 缓存、模板等受保护文件。
var publicUploadSubdirs = []string{"images", "avatars"}

// noDirListingFS 包装 http.FileSystem，拒绝打开目录以避免列出上传目录文件名。
type noDirListingFS struct {
	fs http.FileSystem
}

func (n noDirListingFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if stat.IsDir() {
		_ = f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

// registerPublicUploadRoutes 同时挂载 /uploads/<subpath> 与 /api/v1/uploads/<subpath>
// 白名单子目录，兼容仅反代 /api 的生产环境，同时阻断对其余 uploads 子目录的匿名访问。
func registerPublicUploadRoutes(router *gin.Engine, apiV1 *gin.RouterGroup, uploadsRoot string) {
	for _, sub := range publicUploadSubdirs {
		fs := noDirListingFS{fs: http.Dir(filepath.Join(uploadsRoot, sub))}
		router.StaticFS("/uploads/"+sub, fs)
		if apiV1 != nil {
			apiV1.StaticFS("/uploads/"+sub, fs)
		}
	}
}
