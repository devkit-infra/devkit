# IDL 兼容性

[English](idl-compat.md) | **简体中文**

将当前 IDL 工作区（包括未提交的文件）与某个 Git 版本比较：

```sh
devkit lint --idl-base origin/main
devkit lint --idl . --idl-base HEAD~1
```

`--idl-base` 只运行 `idl-compat` 检查，可在服务目录、项目目录或独立的 IDL 仓库中使用。
用 `--idl` 可以明确指定 IDL 检出目录。无法解析指定版本时，检查会失败。

以下变更会被拒绝：

- 修改字段 ID、字段类型、字段名或 HTTP 绑定；
- 删除在基线版本中未标记为废弃的字段；
- 将字段改为 `required`，或新增 `required` 字段；
- 删除或修改 RPC 方法，包括参数、返回类型、异常和 HTTP 路由；
- 修改 typedef，或删除、修改枚举值；
- 错误码重复，或删除、修改错误码及其消息。

HTTP 绑定包括 `api.*` 注解，以及 `go.tag` 中的 `json`、`query` 和 `form`
字段名。其他标签（如 `db` 和 `validate`）会被忽略。修改 `json` 的 `,string` 选项会改变值的编码，因此也属于破坏性变更；`omitempty` 等其他选项会被忽略。添加保持原有字段名的注解是允许的。
枚举值按数值比较：同一个值的十进制和十六进制（`0x`、`0X`）表示视为等价，负数也是如此。
带前导零的十进制值仍按十进制处理。

错误码从 IDL 仓库 `devkit.yaml` 中 `lint.errors_dir` 指定的目录读取，未设置时读取
`errors/`。允许新增可选字段、方法和错误码。

## 废弃并删除字段

先将字段标记为废弃，并合并该变更：

```thrift
struct Order {
    1: string id
    // @deprecated use id
    2: optional string legacy_id
}
```

行尾的 `// @deprecated` 注释或 `(deprecated)` 注解也可以标记字段。要删除结构体、
联合体或异常，基线版本中该声明本身必须标记为 `@deprecated`。仅将其字段标记为废弃并不足够。

客户端迁移完成后，删除字段并记录其 ID：

```sh
devkit lint --idl . --idl-base origin/main --write-retired-fields
```

将 IDL 仓库根目录下生成的 `retired-fields.json` 与删除操作一起提交：

```json
{
  "version": 1,
  "fields": [
    {"file": "order/order.thrift", "struct": "Order", "id": 2, "name": "legacy_id"}
  ]
}
```

也可以手动添加记录。RPC 参数使用 `service` 和 `method`，代替 `struct`。该文件只能追加：
删除或修改已有记录会导致检查失败。在同一个结构体或方法中，已退役的 ID 和名称不能再次使用，
后续变更同样如此。此记录不用于删除 RPC 方法；请保留已废弃的方法，供旧客户端使用。

## 豁免

单独一行可以用写在该行或上一行的注释豁免：`// devkit:lint-ignore idl-compat`。
在 IDL 仓库的 `devkit.yaml` 里写 `lint: {disable: [idl-compat]}` 可以关闭整个检查，
以基线版本的 `devkit.yaml` 为准：加上这一行的那次变更仍然会被检查，之后的变更才不检查。
一次变更不能关掉检查它自己的那道检查。

## IDL 仓库的 CI

`devkit ngs` 或 `devkit nas` 创建新的本地 IDL 仓库，或克隆空的远程 IDL 仓库时，会写入
GitHub 和 GitLab 流水线以及空的 `retired-fields.json`。显式设置 `CI`
（`--set CI=github`、`gitlab`、`both` 或 `none`，或项目的 `vars`）可选择生成哪些流水线。
已有的 IDL 仓库不会收到这些文件。

流水线会将 pull request 和 merge request 与目标分支比较，并将默认分支上的推送与前一个提交比较。
新仓库的首次推送没有基线，会跳过比较。这些流水线需要 devkit v0.41.0 或更高版本。

流水线里写明了它运行的 devkit 版本（`DEVKIT_VERSION`），即创建仓库时模板的版本。这些文件只写一次，
`devkit update` 不会改 IDL 仓库，所以这个版本要手工提高。什么时候该改由服务里的 `devkit lint` 提示：
IDL 流水线运行的 devkit 比服务模板的版本旧时，规则 `idl-ci-version` 会报出来，并给出应当写入的版本。

要为已有 IDL 仓库添加此检查，请从 devkit-registry 的
`components/kitex-service/idl-ci/` 或 `components/hertz-service/idl-ci/` 复制文件，
渲染后与已有 CI 配置合并。创建第一个服务后，请自行提交 IDL 文件。
