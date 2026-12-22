# 08：同项目任务关联与阻塞提示

Status: resolved

**要构建的内容：** 在任务间创建和解除双向关联或有向阻塞，双方展示状态与历史；拒绝跨项目、自关联、重复、父子阻塞和循环依赖，并验证并发安全。依赖状态只提示，不强制更改流程。

**阻塞依赖：** 06。

**状态：** resolved

- [x] 同项目任务支持双向关联和有向阻塞，双方显示状态和历史；关系可按权限解除。
- [x] 自关联、重复、跨项目、父子阻塞及循环依赖均被拒绝，包括并发写入。
- [x] 依赖完成、取消或重开时提示正确，阻塞不强制改变任务流程。

## Comments

- Implemented and verified relation permissions, bidirectional history, dependency states, cycle prevention under concurrent writes, and candidate pagination.
- PostgreSQL relation tests, frontend relation tests, and frontend production build passed. Windows desktop acceptance completed on an isolated local service.
- Windows desktop: verified candidate pagination, creation and reverse views of both relation types, history, cancellation and reopening hints, completed prerequisite hint, and confirmation/removal. Prerequisite completion was driven through the isolated API; its displayed result was checked in the client.
