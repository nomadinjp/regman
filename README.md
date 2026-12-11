# Regman

[中文](README_zh.md)

Regman is a single Go binary with a CLI for managing private registries. It removes tags by name on Distribution 3 and has been tested with 3.1.2. Other tags pointing to the same digest remain available.

Build with Go 1.25.6 or later using `go build -o regman .`.

## CLI and configuration

```bash
./regman ls
./regman tags team/app
./regman rm team/app:build-1042
```

`ls` and `tags` print one name per line. `rm` requires an explicit `repository:tag`. It exits successfully when it removes the tag or the Registry confirms the tag is already absent. Invalid input, permission errors and failed requests return a nonzero exit code.

Command-line flags take precedence over environment variables, followed by the configuration file. The default file is `~/.regman.yaml`. Use `--config` to select another file.

| Flag | Environment variable | Config key |
| --- | --- | --- |
| `--registry` | `REGMAN_REGISTRY` | `registry` |
| `--user` | `REGMAN_USER` | `user` |
| `--pass` | `REGMAN_PASS` | `pass` |
| `--insecure` | `REGMAN_INSECURE` | `insecure` |

CLI commands use configured Registry credentials first. When both username and password are omitted, they use the Docker keychain. Registry addresses accept an explicit `https://` or `http://` scheme. Enabling `--insecure` skips upstream TLS certificate verification.

## Server-side deletion and storage reclamation

Enable deletion on the Registry service in your Compose file.

```yaml
services:
  registry:
    environment:
      REGISTRY_STORAGE_DELETE_ENABLED: "true"
```

After the last tag is removed, reclaiming disk space requires server-side garbage collection (GC). The included Ansible playbook supports a single Registry 3 instance and defaults to collecting untagged manifests on Sundays at 03:00, server time. Both GC and dry runs temporarily stop the Registry. Deployment, scheduling and recovery are covered in the [Registry GC guide (Chinese)](docs/registry-gc.md).

## License

MIT License.
