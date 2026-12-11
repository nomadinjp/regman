# Regman

[English](README.md)

Regman 用一个 Go 二进制文件提供私有 Registry 的 Web 管理界面和脚本命令。支持在 Distribution 3 上按标签清理镜像，已在 3.1.2 上验证。删除一个标签后，指向同一 digest 的其他标签仍可拉取。

## Web 界面

在源码目录使用 Go 1.25.6 或更高版本运行 `go build -o regman .`。

```bash
./regman serve --registry https://registry.example.com
```

打开 `http://127.0.0.1:8080`，使用 Registry 账号登录。

## 在网页中清理标签

1. **选择仓库。** 页面先读取整个仓库的标签和镜像创建时间，再分页显示。`latest` 固定在顶部，其余从新到旧排列，缺少时间或读取失败的标签排在末尾。
2. **筛选并勾选。** 标签名下方显示平台，每行显示一个浏览器本地时区的创建时间。多平台镜像优先采用索引的创建时间，缺少时取第一个可识别平台的镜像时间。可以勾选单项、当前页或全部匹配项，每批限同一仓库内的 500 个标签。
3. **预览并确认。** 预览列出标签及其 digest，有效期为 5 分钟。执行前会逐项复查，跳过已指向其他镜像的标签。复查与删除是两个请求，其间仍可能发生并发推送。
4. **查看结果。** 在当前会话中可以重新打开最近的删除任务，查看逐项结果、取消剩余操作，或重新预览失败和待核查的项目。

## CLI 与配置

```bash
./regman ls
./regman tags team/app
./regman rm team/app:build-1042
```

`ls` 和 `tags` 每行输出一个名称。`rm` 要求显式指定 `仓库:标签`。删除成功或 Registry 确认标签已不存在时，退出码为 0。参数无效、权限不足或请求失败时返回非零退出码。

全局设置的优先级依次为命令行参数、环境变量、配置文件。默认配置文件为 `~/.regman.yaml`，可用 `--config` 指定其他文件。

| 参数 | 环境变量 | 配置键 |
| --- | --- | --- |
| `--registry` | `REGMAN_REGISTRY` | `registry` |
| `--user` | `REGMAN_USER` | `user` |
| `--pass` | `REGMAN_PASS` | `pass` |
| `--insecure` | `REGMAN_INSECURE` | `insecure` |

CLI 优先使用配置的账号密码，两者均省略时读取 Docker 凭据。Registry 地址支持显式的 `https://` 或 `http://`。启用 `--insecure` 会跳过上游 TLS 证书验证。

## 服务器端删除与空间回收

在 Registry 的 Compose 服务上启用标签删除。

```yaml
services:
  registry:
    environment:
      REGISTRY_STORAGE_DELETE_ENABLED: "true"
```

移除最后一个标签后，释放磁盘空间需要运行服务器端垃圾回收（GC）。仓库附带的 Ansible 方案适用于单实例 Registry 3，默认每周日 03:00 回收无标签 manifest。GC 和 dry-run 均会暂时停止 Registry。部署、暂停和恢复步骤见 [Registry GC 手册](docs/registry-gc.md)。

## 许可证

MIT License。
