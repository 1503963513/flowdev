# 问题跟踪器：本地 Markdown

此仓库的问题和规格说明以 Markdown 文件形式存放在 `.scratch/` 中。

## 约定

- 每个目录存放一个功能：`.scratch/<feature-slug>/`。
- 规格说明位于 `.scratch/<feature-slug>/spec.md`。
- 每个实现任务单独存放在 `.scratch/<feature-slug>/issues/<NN>-<slug>.md`，从 `01` 开始编号；不要将所有任务合并到一个文件中。
- 每个问题文件顶部附近用 `Status:` 行记录分诊状态；技能要求 `ready-for-agent` 时使用该值。
- 评论和对话历史追加到文件末尾的 `## Comments` 小节下。

## 技能要求“发布到问题跟踪器”时

在 `.scratch/<feature-slug>/` 下创建新文件（必要时创建目录）。

## 技能要求“获取相关任务单”时

读取引用路径中的文件。通常用户会直接提供路径或问题编号。

## Wayfinding 操作

供 `/wayfinder` 使用。地图是一个文件，每项任务对应一个子文件。

- 地图：`.scratch/<effort>/map.md`（包含 Notes / Decisions-so-far / Fog 正文）。
- 子任务：`.scratch/<effort>/issues/NN-<slug>.md`，从 `01` 开始编号，并在正文中写明问题。`Type:` 行记录任务类型（`research` / `prototype` / `grilling` / `task`）；`Status:` 行记录 `claimed` / `resolved` 状态。
- 阻塞依赖：在文件顶部附近用 `Blocked by: NN, NN` 行列出依赖项。所列文件全部标记为 `resolved` 后，该任务解除阻塞。
- 当前前沿：扫描 `.scratch/<effort>/issues/`，寻找未关闭、未阻塞且未认领的文件；优先处理编号最小的任务。
- 认领：开始工作前，将 `Status: claimed` 写入文件并保存。
- 解决：在 `## Answer` 下追加答案，将状态设为 `Status: resolved`，然后在 `map.md` 的 `## Decisions so far` 下添加上下文指针（摘要及链接）。
