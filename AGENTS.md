# 仓库约定

## 架构：`.ael/`

- 编辑文件前运行 `ael contract <file>`，遵守 owner、`forbids`、锁定符号与 `verified_by`。
- 改完运行 `ael check --strict`。
- `.ael/` 是只读事实源：改 spec 前先给出 `ael diff` 的影响说明，经潭渊批准后再改，并运行 `ael lock`。
- 查实体用 `ael inspect <id>`，查取舍用 `ael history <id>`。
- 离线参考：`ael doc onboarding`、`ael doc authoring`、`ael doc <Kind>`。

## 检查

- `go vet ./...`
- `go test ./...`

## 提交

- 提交信息用简短的一行中文。
