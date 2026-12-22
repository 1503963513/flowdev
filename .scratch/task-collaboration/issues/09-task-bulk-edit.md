# 09：项目任务列表批量修改

Status: resolved

**要构建的内容：** 当前页最多选择 100 条任务，确认后批量修改负责人、优先级、截止时间、分类或添加/移除标签；逐项重新校验，允许部分成功并展示结果。验证清除字段、未选字段不变、历史、逐任务通知和失败重试。

**阻塞依赖：** 01、02。

**状态：** resolved

- [x] 当前页多选、全选和 100 条上限有效，确认界面准确展示字段和目标值。
- [x] 负责人、优先级、截止时间、分类及标签操作支持逐项校验与部分成功；未选字段不变。
- [x] 结果和失败原因清晰，历史、逐任务通知、权限、归档及失败重试行为正确。

## Comments

- Started request validation in backend/internal/auth/task_bulk_request.go; unit test covers bounds, duplicate IDs, explicit null, operation types and deadline format. Execution, HTTP endpoint, desktop UI and integration tests remain unfinished.

- Expanded request-validation tests for all nullable fields, all operation types, malformed values, and the 100-task boundary. The batch endpoint, per-task execution, desktop integration, and integration tests remain unfinished.

- Implemented project batch API and desktop list selection, confirmation, partial results and failed-item retry. Changes use per-task authorization and version checks; clearing an in-progress assignee is rejected to preserve workflow. PostgreSQL integration tests, Go tests, frontend interaction tests and frontend build passed. Windows desktop manual acceptance remains pending.

- 2026-12-21 Windows 隔离客户端实机验收：本页全选 3 项、取消单项后计数为 2；修改搜索条件和切换列表/看板后选择清零。批量优先级确认页正确展示 3 项及目标“高”，权限不足时显示成功 2 项、失败 1 项和任务编号及原因；将失败任务分派给测试成员后，仅重试失败项，显示成功 3 项、失败 0 项。通过隔离 API 核对三项优先级各有且仅有一条变更历史。批量添加“待复核”标签显示成功 3 项，且看板显示该标签。分类与截止时间设置/清除、标签移除及保留其他标签、负责人变更约束、分页切换、通知的桌面实机验收仍待完成；本次保留隔离环境供继续验收。

- 2026-12-21 后续 Windows 隔离客户端验收：批量移除“待复核”3 项成功，API 核对另一标签保留；分类设置与清除、截止时间设置（2027-01-15 17:00）及清除均为 3 项成功，任务详情历史正确展示。进行中任务清除负责人失败且提示状态限制；待处理任务清除负责人成功。批量转派 1 项成功，另外 2 项权限不足；管理员消息中有对应转派及截止时间变更记录。批量分派后测试成员消息中心出现对应两条新任务消息。11 条任务分页时第一页全选为 10，切换第二页后选择数为 0。后台横幅与提示音已触发测试，等待用户确认实际感知。

- Windows 后台通知最终确认：用户确认看到了由隔离项目批量分派触发的系统横幅，并听到了提示音。上述批量操作 Windows 实机验收完成；本次未修改产品代码，测试使用独立客户端、服务及数据库。
