# 字镜 · FontLens

[English](README.md) · 简体中文

看字样，查字体，知覆盖。

字镜是面向 **Windows 11 x64** 的离线字体浏览工具，以 Go 和 MyGo 构建原生界面，通过 DirectWrite 排版、Direct2D 绘制字体预览。Windows 10 x64 的兼容性尚未验证。

![字镜深色界面，搜索「梦源黑体」后按字重排列的字体列表，右侧显示梦源黑体 SC W9 的中文预览和字表覆盖率](docs/screenshots/fontlens-zh-CN.png)

## 下载

在 [GitHub Releases](https://github.com/CopilotForge/FontLens/releases) 下载 `FontLens-vX.Y.Z-win-x64.exe`，双击即可运行，无需安装。自 v0.6.0 起可切换中英文界面。

## 功能

- **浏览与查找**。浏览系统及当前用户安装的字体，也可递归读取本地文件夹。支持 TTF、OTF、TTC、OTC、WOFF 和 WOFF2，可按全名、字体记录中的各语言家族名或文件名搜索，按格式筛选，并按名称自然排序。同一范围内全名相同的字体面只显示首次扫描到的一份。
- **预览与对比**。列表用各字体自身绘制家族名。详情和对比页共用预览文案，支持并排比较 2–4 个字体面。预览使用指定文件中的字体面，缺字位置留空。可编辑 12 种文学预设或输入自定义文案，调整字号、行距、可变字体轴值，或选择命名实例。
- **查看字体信息**。在「概览」查看字样和字符集覆盖，切换到「属性」「名称」或「表目录」搜索记录，分页读取原始表字节。
- **检查字符集覆盖**。统计 GB2312、GBK、GB18030-2022、通用规范汉字表、Big5、HKSCS、日韩字表和 Unicode 17.0 区块的覆盖数、百分比及缺字数。可只看有缺字的项目，导入自定义 UTF-8 字表，或拖动字表卡片调整顺序。
- **自定义界面**。支持简体中文和英文，可选择浅色、深色或跟随系统，并记住界面语言、来源目录、分栏宽度和预览文案。

## 快速上手

1. 在侧栏选择「全部」或「系统字体」，也可点击「添加文件夹」浏览本地字体库。选择目录树中的节点即可缩小浏览范围。
2. 选择字体行查看详情和覆盖统计，双击打开字体文件。通过右键菜单可复制家族名、复制字体文件以便粘贴到其他目录，或在文件资源管理器中定位并选中字体文件。
3. 勾选 2–4 行后点击「对比」，使用同一文案并排查看。

首次启动时，Windows 的首选语言为中文则显示简体中文，其他情况下显示英文。点击侧栏底部的「English」或「中文」即可切换。更多操作见 [使用指南](docs/USER.zh-CN.md)。

浏览、预览和覆盖统计均可离线使用。移除来源会保留原字体文件。`%LocalAppData%\FontLens\` 下的 `settings.json` 保存偏好设置，`charsets.json` 保存导入字表，`index.db` 保存 SQLite 缓存。点击侧栏的「管理缓存」可查看磁盘占用，清理字体索引和覆盖统计。

界面默认使用 CPU 绘制。如需启用 GPU 界面加速，可在启动前设置环境变量 `MYGO_GPU=1`。

## 构建与验证

安装 **PowerShell 7** 和 **Go 1.27.3** 后，在仓库根目录运行以下命令。

```powershell
$env:CGO_ENABLED = "0"
$env:GOFLAGS = "-mod=readonly"
go tool mygo build -platform windows/amd64 -skip-installer
```

首次构建会下载 Go 依赖，包括锁定的 MyGo v0.10.0。产物位于 `dist/windows-amd64/FontLens.exe`，图标与应用数据均已内嵌，可单独分发该 EXE。

提交改动前运行静态检查与内置自检。

```powershell
go vet ./...
go tool mygo vet
./dist/windows-amd64/FontLens.exe --self-check | Out-Host
./dist/windows-amd64/FontLens.exe --version | Out-Host
```

自检覆盖字表分母、导入校验、名称排序与去重、系统字体枚举、字体读取、预览及缓存。也可使用 `./dist/windows-amd64/FontLens.exe --self-check "C:\Fonts\example.ttf" "FontLens 字镜 123" | Out-Host` 检查指定字体和文案。自检失败时进程返回非零退出码。

## 贡献与发布

向 `main` 提交 PR，标题遵循 Angular Commit Message Guidelines。Windows 工作流配置了格式与静态检查、便携 EXE 构建、版本校验、自检和启动检查，构建产物保留 7 天。

准备发布时，在同一个 PR 中更新 [`mygo.json`](mygo.json) 的版本号并添加 `releases/vX.Y.Z.md`。版本变更合并到 `main` 后触发发布流程，构建并验证该提交，再将 `FontLens-vX.Y.Z-win-x64.exe` 上传到 GitHub Releases。

## 源码结构

| 路径 | 职责 |
| --- | --- |
| `main.go`、`internal/app/` | 入口、应用生命周期、原生界面、设置与自检 |
| `internal/fonts/` | 字体枚举、解析、属性与原始表读取 |
| `internal/preview/` | DirectWrite 预览与文学文案 |
| `internal/coverage/`、`internal/codepoints/` | 内置与导入字表、覆盖统计、码位集合 |
| `internal/store/` | SQLite 字体索引与覆盖缓存 |

## 数据与许可

项目源码采用 [MIT 许可证](LICENSE)。内置字表保存在 `internal/coverage/data/`。GB18030 实现级别 3 包含 2024 年修改单。Unicode 17.0 区块的分母排除未分配、代理和私用码位，私用区单列。版本、计数口径和数据来源见 [内置字表](docs/CHARSETS.zh-CN.md)。

文学文案的原作和出处见 [预览文案出处](docs/PREVIEW_TEXTS.zh-CN.md)，依赖和数据许可见 [第三方许可](third_party/licenses/README.md)。
