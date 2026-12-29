# Fork devkit

[English](forking.md) | **简体中文**

Fork 时需要更改三个框架仓库的 GitHub 所有者、发布自己的签名公钥，并重新发布框架。
请在使用 fork 生成服务之前完成这些步骤。

## 1. 更改所有者

将 `devkit`、`devkit-common` 和 `devkit-registry` 克隆到同一父目录下，保持工作区干净，然后预览更改：

```sh
cd devkit
scripts/set-org.sh --all --dry-run acme-inc
scripts/set-org.sh --all acme-inc
```

`--all` 会更新三个并列的仓库。不加它时，`scripts/set-org.sh acme-inc` 只更新脚本所在的
`devkit` 仓库。`--dry-run` 只列出文件，不写入任何内容。脚本会先检查所有选中的仓库并准备好
全部替换内容，然后才写入；写入失败或被中断时会恢复原文件并删除临时文件。脚本跳过 `.git`、`bin`、`dist`、符号链接和二进制文件。如果 `devkit-registry` 的各组件在 `CommonModule` 中声明了不同的所有者，`--all` 会在写入任何文件前报错；请先统一这些所有者。
如果所有选中的仓库都已使用目标所有者，脚本会成功退出且不做任何更改。使用 `--all` 时，
只要有一个选中的仓库使用不同的所有者，脚本就会继续执行。预览时也会列出只读文件。

在每个仓库中用 `git diff` 检查更改，然后运行：

```sh
(cd ../devkit-common && go mod tidy && go test ./...)
(cd ../devkit && go mod tidy && make build)
```

## 2. 生成并保护签名密钥

`idl/devkit.yaml` 及其指定的 Redis 键登记表都需要签名。
`devkit lint`（规则 `registry-signed`）使用编译进 devkit 的公钥验证 `idl/registry.sig`。
此规则不能通过配置关闭。

负责授权的人在自己的终端中运行：

```sh
devkit registry keygen
devkit registry passwd
```

- `keygen` 将私钥写入 `~/.config/devkit/registry.key`，权限为 0600，不会覆盖已有密钥。
  它会打印 base64 编码的公钥。
- `passwd` 使用至少 12 个字符的口令加密私钥（Argon2id 和 AES-256-GCM）。再次运行可更改口令。
  口令只能在终端中输入。

请安全备份受保护的私钥，绝不要提交私钥。
`--key <file>` 可选择其他密钥文件，例如测试用的临时密钥。

将 `devkit/internal/registry/pubkey.go` 中的 `teamPublicKey` 替换为 `keygen` 打印的公钥，然后重新构建：

```sh
cd devkit
make build
```

## 3. 签名 IDL 登记表

所有者在每个项目目录或该项目的 IDL 仓库内运行：

```sh
/path/to/devkit/bin/devkit registry sign
/path/to/devkit/bin/devkit registry verify
```

`sign` 会显示自上次有效签名以来的更改。受保护的密钥通过输入口令确认签名；未受保护的密钥需要输入
`sign` 确认。签名需要有人在终端前操作：没有 `--yes`，也不会从参数、文件或环境变量读取口令。
如果等待确认期间登记表发生了变化，则不会签名。

将 `idl/registry.sig` 与已签名的文件一起提交并推送。这些文件每次更改后都要重新签名。
`--idl <dir>` 可选择其他 IDL 目录。

## 4. 重新发布 fork

1. 提交并推送 `devkit-common`，等待其 CI 通过，然后发布新的 `devkit-common` 版本标签。
2. 提交并推送 `devkit`，等待 `main` 上的 `ci` 通过，然后发布新的 devkit `vX.Y.Z` 标签。
   发布工作流会发布二进制文件。
3. 在 `devkit-registry` 的**两个**组件中，将 `CommonVersion` 和 `post_update` 里写明的
   `devkit-common` 版本设为新的 common 版本，并将 `DevkitVersion` 设为新的 devkit 版本。
   提升两个组件的版本，添加更新日志并更新 `registry.json`。运行
   `python3 scripts/check.py`，推送分支，再用 `scripts/publish.sh` 发布
   （见 [registry.md](registry.md)）。
4. 为团队安装 fork 的 devkit。检查 `~/.devkit/config.yaml` 中是否显式覆盖了
   `registry_repo` 或 `devkit_repo`。
5. 对已有服务，将导入路径和模块路径更新为新的所有者，运行 `devkit update`，再运行 `make lint`。

轮换签名密钥时重复第 2 到第 4 步：先将旧私钥移到安全的备份位置，因为 `keygen` 不会覆盖它。
每个项目都必须用新密钥重新签名，所有开发者和 CI 流水线都必须使用新的 devkit 版本。

## 身份配置

devkit-common v0.86.0 不再提供特定项目的默认签发方、受众或服务身份目录。
新服务拿到的是项目的签发方：IDL 仓库 `devkit.yaml` 里的 `project.auth_issuer`；没有设置时，
取项目中已有服务一致写明的那个签发方；项目里还没有服务启用认证时，取项目目录名。
可用 `--set AuthIssuer=<issuer>` 覆盖。已有服务写的签发方不一致，或者启用了认证却没有写签发方
（它们之前用的是旧的默认值）时，devkit 不去猜：新服务改为读取 `AUTH_JWT_ISSUER`，没有它就不启动，
`ngs` / `nas` 会说明这一点。设置一次 `project.auth_issuer`，之后的每个服务都会用它。
升级已有服务前，请按照服务中 `conf/README.zh-CN.md` 的升级说明操作。

## 共享库

将共享 Go 代码作为独立模块发布，并打版本标签：

```sh
cd lib
git tag v1.0.0
git push origin v1.0.0

cd ../order
go mod edit -dropreplace=github.com/acme-inc/shop-lib
GOWORK=off go get github.com/acme-inc/shop-lib@v1.0.0
GOWORK=off go mod tidy
GOWORK=off go build ./...
```

如果模块位于仓库的子目录中，标签要加上该目录前缀，例如 `lib/v1.0.0`。不要移动已发布的标签。

对于私有模块，在项目的 `devkit.yaml` 中设置 `go_private: true`，或直接配置 Go：

```sh
go env -w GOPRIVATE=github.com/acme-inc,gitlab.example.com/acme-inc
```

`GOPRIVATE` 让 Go 直接获取匹配的模块，不经过公共模块代理和校验和数据库。
Git 仍需要凭据：`devkit auth <gitlab-url>`、SSH 密钥或 `~/.netrc`。

- GitHub Actions：生成时设置了 `GoPrivate` 的服务使用 `ORG_READ_TOKEN` 密钥，该令牌需要有私有模块的读取权限。
- GitLab CI：job token 会写入 `~/.netrc`；需要在每个私有库的 job token 权限中允许该服务访问。
- Docker：使用 BuildKit 构建，并传入 `--build-arg GOPRIVATE=...` 和
  `--secret id=netrc,src=<netrc file>`。

本地开发使用项目的 `go.work`，它由 `devkit update` 维护。
所有服务都改为依赖已发布的版本之后，项目可以在 IDL 仓库的 `devkit.yaml` 里打开一条规则来保持这个状态：

```yaml
lint:
  no_local_replace: true
```

之后 `devkit lint`（`make lint`、pre-push 钩子和 CI）会拒绝已提交的 `go.mod` 中指向本地路径的 `replace` 指令
（规则 `no-local-replace`）。替换为其他模块版本仍然允许，单独一行可以用
`//devkit:lint-ignore no-local-replace` 豁免。项目不打开就不检查：`lib` 和服务放在一起的项目
（同一个仓库，或者还没有服务器）正是靠这样的 replace 构建的。
