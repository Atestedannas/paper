# 服务器自动更新（不依赖 GitHub Actions）

服务器每次更新结束约一分钟后检查 main 分支。有新提交才运行测试、构建、部署；后端和前端任一仓库更新均触发。手动执行与定时执行共用锁。独立源代码缓存位于 /var/lib/paper-update，运行目录 /opt/paper 的 .env、上传文件和数据库不会被 git reset 覆盖。

## 安装和切换

适用于 Linux + systemd，需 root 或免密 sudo。先安装 Git、curl、Go（符合 go.mod）、Node 20 和前端 package.json 指定版本的 pnpm；私有仓库需给服务器配置只读仓库凭证，HTTPS 公共仓库无需密钥。登录服务器的 SSH 密钥不等于读取 GitHub 仓库的密钥。不要将私钥写进仓库。

从本次修改后的项目目录执行：

```bash
sudo bash scripts/install_paper_auto_update.sh
sudoedit /etc/paper-update.conf
sudo systemctl start paper-update.service
sudo journalctl -u paper-update.service -n 100 --no-pager
```

配置中的端口、健康地址、服务名称和目录必须与实际部署相符。确认已有服务 ExecStart 指向 /opt/paper/paper-server；该脚本沿用现有后端安装器。前端默认位于同一目录，由现有 Web 服务器提供。若实际路径不同，先调整部署，不要直接开启定时器。只更新后端时将 FRONTEND_REPO 设为空。

首次更新成功后，在 GitHub 仓库 Actions 页面停用旧的 Deploy backend 工作流，并确认没有部署任务仍在运行，再执行：

```bash
sudo systemctl enable --now paper-update.timer
sudo systemctl list-timers paper-update.timer
```

此后向配置分支 git push 即可，不需要手动 SSH。当前工作区未提交的修改不会被部署。旧 Actions 文件暂保留，避免尚未完成迁移就失去原有部署入口；不得同时运行两个部署通道。

## 手动更新、日志和停用

```bash
sudo systemctl start paper-update.service
sudo journalctl -fu paper-update.service
sudo systemctl disable --now paper-update.timer
```

最后成功版本：/var/lib/paper-update/success。失败不会更新版本记录，下次检查会重试。构建前会运行现有部署所使用的 Go 测试；编译或测试失败不会触碰运行中的程序。服务启动或健康检查失败会恢复旧二进制（首次安装没有旧版本可恢复）。数据库迁移、配置和前后端并非整体事务回滚；有数据库迁移的版本需另行准备备份和兼容性方案。

前端先构建，再在后端健康后复制静态资源，最后替换 index.html。保留旧哈希资源以兼容已打开的页面，长期运行后可按保留期限人工清理。复制失败时保持旧入口并在下一轮重试；不保证整个前端目录原子替换。日志中包含构建和服务错误，勿公开包含应用敏感数据的日志。

本地目录页码刷新依赖服务器上已有的 LibreOffice、Python 和 PDF 文本提取库。部署脚本不自动安装这些组件，不改变 OCR_ENABLED；缺失本地排版依赖仍按应用原有流程转复核。

## 本地验证

```bash
python scripts/test_server_deploy.py
```

测试在临时目录用模拟服务验证启动失败回滚、健康失败回滚和成功部署，不操作真实 systemd。真实服务器安装和健康验证需另行完成。
