# Regman

[中文](README_zh.md)

Regman is a single Go binary with a Web UI and CLI for managing private registries. It removes tags by name on Distribution 3 and has been tested with 3.1.2. Other tags pointing to the same digest remain available.

## Web UI

Build with Go 1.25.6 or later using `go build -o regman .`.

```bash
./regman serve --registry https://registry.example.com
```

Open `http://127.0.0.1:8080` and sign in with a Registry account.

## Clean up tags in the browser

1. **Choose a repository.** Regman reads tag names and image creation times across the repository before paginating. It pins `latest` first, then lists tags newest first. Missing or unreadable dates appear last.
2. **Filter and select tags.** Each row lists platforms below the tag and shows one creation time in your local timezone. Multi-platform tags use the index timestamp when available, then fall back to the first identified platform image. Select individual tags, the current page, or all matches, up to 500 tags from one repository per batch.
3. **Preview and confirm.** The preview lists each tag and its digest and is valid for five minutes. Regman rechecks each digest before deletion and skips tags that moved. A concurrent push can still occur between the check and deletion.
4. **Review results.** Reopen the most recent job in the same session to see individual outcomes, cancel remaining work, or preview failed or unconfirmed items again.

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
