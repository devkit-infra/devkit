# IDL compatibility

**English** | [简体中文](idl-compat.zh-CN.md)

Compare the current IDL working tree, including uncommitted files, with a Git revision:

```sh
devkit lint --idl-base origin/main
devkit lint --idl . --idl-base HEAD~1
```

`--idl-base` runs only the `idl-compat` check. It works in a service, in a project
directory, or in a standalone IDL repository. Use `--idl` to name the IDL checkout
explicitly. An unknown revision fails the check.

The check rejects:

- changed field IDs, field types, field names and HTTP bindings;
- deleted fields that were not deprecated in the baseline;
- fields changed to `required`, and new `required` fields;
- deleted or changed RPC methods, including arguments, return types, exceptions and HTTP routes;
- changed typedefs and removed or changed enum values;
- duplicate error codes, and removed or changed error codes or their messages.

HTTP bindings include `api.*` annotations and the `json`, `query` and `form`
field names in `go.tag`. Other tags, such as `db` and `validate`, are ignored. Changing the `json` option `,string` is also a breaking change because it changes how the value is encoded; options such as `omitempty` are ignored.
Adding an annotation that preserves the existing field name is allowed.
Enum values are compared numerically: decimal and hexadecimal (`0x`, `0X`)
representations of the same value are equivalent, including negative values.
Integer literals follow thriftgo 0.4.5: hexadecimal (`0x`/`0X`), leading-zero octal (for example `010` equals `8`), and decimal.

Error codes are read from `lint.errors_dir` in the IDL repository's `devkit.yaml`,
or from `errors/` when that setting is absent. Adding optional fields, methods and
error codes is allowed.

## Retiring a field

First mark the field as deprecated and merge that change:

```thrift
struct Order {
    1: string id
    // @deprecated use id
    2: optional string legacy_id
}
```

A trailing `// @deprecated` comment or a `(deprecated)` annotation also marks a
field. To delete a struct, union or exception, the declaration itself must be
marked `@deprecated` in the baseline. Deprecating only its fields is not enough.

After clients have migrated, delete the field and record its ID:

```sh
devkit lint --idl . --idl-base origin/main --write-retired-fields
```

Commit the resulting `retired-fields.json` at the root of the IDL repository
together with the deletion:

```json
{
  "version": 1,
  "fields": [
    {"file": "order/order.thrift", "struct": "Order", "id": 2, "name": "legacy_id"}
  ]
}
```

You can also add the entry by hand. For an RPC argument, use `service` and
`method` instead of `struct`. The record is append-only: removing or changing an
existing entry fails the check. A retired ID or name cannot be reused in the same
struct or method, including in later changes. Deleted RPC methods cannot be
removed through this record; keep deprecated methods available to old clients.

## Opting out

One line opts out with a comment on it or on the line above:
`// devkit:lint-ignore idl-compat`. The whole check is switched off with
`lint: {disable: [idl-compat]}` in the IDL repository's `devkit.yaml`, and it
is the baseline's `devkit.yaml` that counts: the change that adds the line is
still checked, the changes after it are not. A change cannot switch off the
check that judges it.

## IDL repository CI

When `devkit ngs` or `devkit nas` creates a new local IDL repository, or clones an
empty remote IDL repository, it writes GitHub and GitLab pipelines and an empty
`retired-fields.json`. An explicit `CI` setting (`--set CI=github`, `gitlab`,
`both` or `none`, or the project's `vars`) selects which pipelines are written.
Existing IDL repositories receive none of these files.

The pipelines compare pull requests and merge requests with their target branch,
and pushes to the default branch with the previous commit. The first push of a
new repository has no baseline and skips the comparison. The pipelines require
devkit v0.41.0 or later.

The pipelines name the devkit they run (`DEVKIT_VERSION`): the version of the
template the repository was created with. They are written once and `devkit
update` does not touch the IDL repository, so the version is raised by hand.
`devkit lint` in a service says when: rule `idl-ci-version` reports an IDL
pipeline that runs an older devkit than the service's template, with the
version to write there.

To add the check to an existing IDL repository, copy the files from
`components/kitex-service/idl-ci/` or `components/hertz-service/idl-ci/` in
devkit-registry, render them, and merge them with any existing CI configuration.
Commit the IDL files yourself after creating the first service.
