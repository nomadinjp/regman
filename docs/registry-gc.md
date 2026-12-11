# Registry 3 垃圾回收

[返回使用指南](../README_zh.md)

这套 Ansible 任务适用于使用 Docker Compose 和 filesystem 存储的单实例 Registry 3。Web 或 CLI 删除标签后，其他镜像仍在引用的共享层会保留。默认回收策略会清理无标签 manifest，因此仅通过 digest 使用的镜像也可能被回收。需要长期保留的镜像请保留一个标签。

**GC 和 dry-run 都会停服。** 在维护窗口暂停 CI 推送、删除操作和其他部署任务。脚本通过项目目录中的文件锁避免自身重复执行。

## 部署与预演

服务器需要 Docker Compose v2、Bash 和 `flock`。从控制端运行下面的 playbook，替换 inventory、目标主机和服务器上的 Compose 项目目录。部署账号需要有权写入项目目录及 root 的 crontab。

```bash
ansible-playbook -i inventory ansible/setup-registry-gc.yml \
  -e target_hosts=your-registry-server \
  -e registry_project_path=/path/to/registry \
  -e registry_gc_schedule_enabled=false
```

此命令生成 `registry-gc.sh`，并禁用每周任务，方便先检查回收范围。脚本复用现有 Compose 服务的镜像、环境变量和挂载。若需在 GC 后保留无标签 manifest，部署时另加 `-e registry_gc_delete_untagged=false`，重新部署时也保留这个参数。

在服务器上预演：

```bash
sudo /path/to/registry/registry-gc.sh --dry-run
```

脚本确认恰有一个 Registry 服务容器正在运行，停止该服务，启动一次性容器执行 GC。确认 GC 容器已移除后，脚本重新启动 Registry。检查预演输出和服务状态，确认回收范围后，可在维护窗口手动执行实际回收：

```bash
sudo /path/to/registry/registry-gc.sh
```

## 启用或暂停每周任务

重新运行部署命令，将 `registry_gc_schedule_enabled=false` 改为 `true` 即可启用每周任务。默认使用服务器时区，每周日 03:00 运行，输出写入 Compose 项目目录的 `gc.log`。部署时省略该参数也会启用任务。

要暂停后续调度，在控制端执行：

```bash
ansible-playbook -i inventory ansible/pause-registry-gc.yml \
  -e target_hosts=your-registry-server
```

暂停任务会移除 root 的每周 cron 条目。已经开始的 GC 会继续执行，部署的脚本仍可手动运行。

## 中断与恢复

如果 GC 返回非零状态且一次性容器已移除，脚本会尝试恢复 Registry 并返回 GC 的退出码。若脚本被中断或 GC 容器仍存在，Registry 可能保持停止状态。

在服务器的 Compose 项目目录检查容器：

```bash
docker compose ps --all
docker ps --all --filter name=regman-gc-
```

确认本次 GC 已结束、一次性容器已移除后，再恢复服务并检查日志：

```bash
docker compose start registry
docker compose logs --tail 50 registry
```

如果自定义了 Compose 文件或服务名，手动命令也要使用相同的 `-f` 参数和服务名。随后通过平时使用的 Registry 地址验证登录和拉取。

## 部署参数

| 参数 | 默认值 | 用途 |
| --- | --- | --- |
| `registry_project_path` | `/root/registry` | 服务器上的 Compose 项目绝对路径，脚本和日志也位于此处 |
| `registry_compose_file` | `compose.yml` | 项目目录中的 Compose 文件 |
| `registry_service` | `registry` | Compose 服务名 |
| `registry_gc_config_path` | `/etc/distribution/config.yml` | GC 容器内的 Registry 配置路径 |
| `registry_gc_schedule_enabled` | `true` | 启用每周 cron 任务 |
| `registry_gc_delete_untagged` | `true` | 将 `--delete-untagged` 写入脚本，影响手动及定时执行 |
| `cron_weekday`、`cron_hour`、`cron_minute` | `0`、`3`、`0` | 服务器本地时间的星期、小时和分钟 |
