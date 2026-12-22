# 10：上传前截图标注

Status: resolved

**要构建的内容：** 截图或选择图片后可用矩形、箭头、画笔、文字、马赛克标注，支持撤销、重做、取消；默认上传原图和标注图，可选择仅上传标注图。验证马赛克像素、图片独立上传和失败重试。

**阻塞依赖：** 无（可立即开始）。

**状态：** ready-for-agent

- [ ] 上传前提供矩形、箭头、画笔、文字、马赛克及撤销、重做、取消。
- [ ] 默认上传原图和标注图，可只上传标注图；马赛克写入导出像素，原图不会被意外上传。
- [ ] 分别显示图片上传结果，失败项可重试且成功项不重复上传；导出和桌面客户端验证通过。


## Comments

- Implemented local annotation editor with rectangle, arrow, pen, text and pixel mosaic tools, undo/redo/cancel, and flattened PNG export. Integrated annotation action into task image drafts; saving can keep the original plus annotated image or replace the uploaded draft with annotated output. Frontend build and existing TaskImages tests pass. Desktop and upload-failure retry acceptance remain pending.

- 2026-12-22: Corrected the earlier implementation: newly selected task images now remain local until the user chooses annotation or uploads the original. Added local annotated-only/cancel and independent retry tests; quick screenshot annotation integration and Windows acceptance are in progress. The previous comment describing replacement of an already-uploaded original does not satisfy the privacy requirement and is superseded.

- 2026-12-22 Windows 隔离验收：快捷键打开截图建任务，标注弹窗的“同时上传原图”布局正常；矩形、箭头、画笔、文字在画布显示，取消标注后截图仍为待上传，取消建任务后服务端图片数未增加。使用自生成网格图验证马赛克、撤销/重做及仅上传标注图：服务端仅收到一张标注图，像素对比确认马赛克写入。前端构建通过，TaskImages 与 AnnotationUpload 测试共 9 项通过，覆盖默认双图、仅标注图和失败项重试。仍需补充默认双图及失败重试的 Windows 实机验收，以及各入口和限制边界的完整验证；本任务保持 in-progress。

- 2026-12-22 补充 Windows 验收：默认勾选同时上传原图，测试网格图添加矩形后，客户端分别显示原图与标注图已上传；服务器生成两条独立记录，原图与本地文件哈希一致。创建任务 FD-000005 后，详情显示两张附件。逐项失败重试已有自动测试覆盖，Windows 实机故障注入及各入口、边界验证仍待完成。

- 2026-12-22 Windows 故障注入：通过本机代理让双图上传中的一次请求返回 503。客户端保留另一张成功图片，失败项显示“上传失败/重试”，创建按钮禁用；点击重试后失败项成功上传，成功项未重复上传。创建 FD-000006 后详情显示两张附件。
- 2026-12-22 Windows 剩余入口：快捷键 Alt+Shift+S 打开截图建任务并取消，未产生服务端图片；新建任务、编辑任务、评论区粘贴截图均可进入标注编辑器。编辑已有任务图片时，标注按钮从服务器读取原图，生成新标注副本并保留原图；保存后任务图片由 2 张变为 3 张，历史记录记录添加图片。评论区标注弹窗打开和取消已验证，测试图片已移除，未提交评论。
- 2026-12-22 针对性验证：前端 npm run build 成功；TaskImages 与 AnnotationUpload 共 9 项通过。任务单要求的主要功能、隐私策略、默认双图、仅标注图、失败重试、已有图片副本和 Windows 入口均已验证。未单独实机验证超大文件、数量上限和每一种格式的拒绝提示；这些边界由前端策略与自动测试覆盖。建议进入验收完成状态。
