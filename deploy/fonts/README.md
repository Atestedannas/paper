# Linux 学术论文渲染字体别名配置

`65-academic-zh.conf` 与线上生产服务器 `/etc/fonts/conf.d/65-academic-zh.conf` 完全一致，用于消除 LibreOffice Headless 渲染 DOCX/PDF 时因缺失 Windows/WPS 字体别名而回退到宽大 `DejaVu` 字体导致的页码漂移与流程图文本框裁字。

## 安装（宿主机 / Docker）

```bash
# 1. 安装开源替代字体包（Ubuntu / Debian）
sudo apt-get update && sudo apt-get install -y \
  fonts-noto-cjk fonts-liberation fonts-crosextra-carlito fonts-crosextra-caladea fonts-opensymbol

# 2. 复制 fontconfig 配置并刷新缓存
sudo cp deploy/fonts/65-academic-zh.conf /etc/fonts/conf.d/65-academic-zh.conf
sudo fc-cache -fv
```

## 验证清单

以下每条命令应返回对应中文字体或 `Liberation`/`OpenSymbol`，不得出现 `DejaVu`：

```bash
fc-match "SimSun"
fc-match "宋体"
fc-match "SimHei"
fc-match "黑体"
fc-match "DengXian"
fc-match "等线"
fc-match "Times New Roman"
fc-match "TimesNewRomanPSMT"
fc-match "Calibri"
fc-match "Cambria"
fc-match "Symbol"
```

> 说明：如模板含明显笔误字体名（如 `time`），建议在文档物理归一化阶段修正为 `Times New Roman`，而非写入全局 fontconfig。
