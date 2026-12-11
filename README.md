# Regman (Registry Manager) 🐳

`regman` is a lightweight, Go-based CLI tool designed to manage Docker V2 private registries. It enables you to list repositories, query tags, and perform deep image deletions (including cleanup of backend storage indexes).

## ✨ Features

- **Multi-layered Configuration**: Supports command-line flags, environment variables (`REGMAN_*`), and a config file (`~/.regman.yaml`).
- **Smart Authentication**:
  - Supports Basic Auth (username/password).
  - **Automatic Docker Credentials Integration**: If no credentials are provided, it automatically reads login info from `~/.docker/config.json`.
- **Compliant Deletion**: Follows the Docker Registry V2 API strictly by retrieving the Manifest Digest before executing the DELETE request.
- **Automated Maintenance**: Includes a generalized Ansible Playbook for server-side Garbage Collection (GC) and empty index cleanup.

## 🚀 Installation

Ensure you have Go 1.21+ installed:

```bash
git clone <your-repo-url>
cd regman
go build -o regman
```

## ⚙️ Configuration

Configure `regman` using the following (ordered by priority):

1. **CLI Flags**: `--registry`, `--user`, `--pass`, `--insecure`
2. **Environment Variables**:
   ```bash
   export REGMAN_REGISTRY="my-registry.com"
   export REGMAN_USER="admin"
   export REGMAN_PASS="password"
   ```
3. **Config File** (`~/.regman.yaml`):
   ```yaml
   registry: "my-registry.com"
   user: "admin"
   pass: "password"
   insecure: true
   ```

## 📖 Usage

### List all repositories
```bash
./regman ls
```

### List all tags for an image
```bash
./regman tags my-app
```

### Delete a specific image/tag
*Note: Deletion must be enabled on the server side.*
```bash
./regman rm my-app:v1.0.1
```

---

## Server-side deletion and storage reclamation

Enable deletion on the Registry service in your Compose file.

```yaml
services:
  registry:
    environment:
      REGISTRY_STORAGE_DELETE_ENABLED: "true"
```

After the last tag is removed, reclaiming disk space requires server-side garbage collection (GC). The included Ansible playbook supports a single Registry 3 instance and defaults to collecting untagged manifests on Sundays at 03:00, server time. Both GC and dry runs temporarily stop the Registry. Deployment, scheduling and recovery are covered in the [Registry GC guide (Chinese)](docs/registry-gc.md).

## 🏗️ Project Structure

```text
/regman
  /cmd          # Cobra command implementations (ls, tags, rm, root)
  /ansible      # Automation maintenance tools (Playbook)
  main.go       # Program entry point
  design.md     # Design specification
  go.mod        # Dependency management
```

## 📄 License

MIT License
