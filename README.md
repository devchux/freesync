# FreeSync

FreeSync turns your own cloud or server storage into a drive on your computer. Its mount presents remote files in Finder, Windows File Explorer, or a Linux file manager and fetches data on demand. You can connect S3, Azure Blob, a VPS over SFTP, or Cloudinary.

## Install from source

### With Make

Run `make help` from the FreeSync checkout to see the available commands.

For Finder mounting, install [Homebrew](https://brew.sh/) and the Xcode Command Line Tools (`xcode-select --install`), then run:

```sh
make deps-macos
make install-macos
make setup
make mount
```

`make deps-macos` installs Go and macFUSE when missing and downloads the Go modules. Complete any system approval or restart macFUSE requests before mounting. [macFUSE setup guide](https://github.com/macfuse/macfuse/wiki/Getting-Started)

For the CLI alone, install Go, then run `make deps`, `make install`, and `make setup`. Use `make list` to list remote objects. The install targets put `freesync` in `~/.local/bin` by default. Add that directory to your PATH to run `freesync` from anywhere, or override the destination with `make install PREFIX=/your/prefix`.

### Linux with FUSE 3

1. Install [Go](https://go.dev/dl/) 1.27.4 or later, Make, a C compiler, and FUSE 3 development headers and runtime. On Debian or Ubuntu, install the system packages with:

   ```sh
   sudo apt install make gcc pkg-config fuse3 libfuse3-dev
   ```

2. From the FreeSync checkout, run:

   ```sh
   make deps-linux
   make install-linux
   make setup
   make mount
   ```

3. Open `~/FreeSync` in your file manager. To unmount, press **Ctrl+C** in the terminal or run `fusermount3 -u "$HOME/FreeSync"` in a second terminal. The host must allow user mounts through `/dev/fuse`.

### Windows with WinFsp

1. Install [WinFsp](https://winfsp.dev/rel/) on the Windows machine. If you're building there, also install [Go](https://go.dev/dl/) 1.27.4 or later.
2. From the FreeSync checkout in PowerShell, build and run the mount-enabled CLI:

   ```powershell
   $env:CGO_ENABLED = "0"
   go build -tags winfsp -o freesync.exe ./cmd/freesync
   .\freesync.exe drive setup
   .\freesync.exe drive mount
   ```

   To build the Windows executable from macOS or Linux, run `make build-windows` and copy `bin/freesync-windows-amd64.exe` to the Windows machine.

3. Open the drive letter printed by FreeSync in File Explorer. The mount uses the first available letter from `F:` through `Z:`. Press **Ctrl+C** in the terminal to unmount. Remote paths are case-sensitive. The mount hides Windows reserved names and names with unsupported characters.

### Manual macOS installation with Finder mounting

1. Install [Go](https://go.dev/dl/) 1.27.4 or later. Confirm it is on your PATH with `go version`.
2. Install the Xcode Command Line Tools if you haven't already. Run `xcode-select --install` and finish the installer.
3. Download and install [macFUSE](https://github.com/macfuse/macfuse/wiki/Getting-Started). Follow its instructions for your macOS version, including any required system approval or restart. macFUSE supplies both the headers used to build FreeSync and the runtime used to mount the drive.
4. Open a terminal in the FreeSync checkout and build the executable.

   ```sh
   CGO_ENABLED=1 go build -tags macfuse -o freesync ./cmd/freesync
   ./freesync --help
   ```

### Manual CLI installation without mounting

For provider setup and listing only, install [Go](https://go.dev/dl/) 1.27.4 or later and run the following from the checkout. This build does not require macFUSE.

```sh
go build -o freesync ./cmd/freesync
./freesync --help
```

On Windows, use `go build -o freesync.exe ./cmd/freesync` and run `.\freesync.exe` in PowerShell in place of `./freesync`.

## Connect your storage

Use `freesync drive setup` to connect existing provider storage, then `freesync drive mount` to open it. To connect a drive on a FreeSync server, run `freesync drive setup --backend managed --server https://drive.example.com --drive team --email alice@example.com`, then use the same mount command. Setup saves the default connection on this computer. FreeSync prompts for the managed account password each time.

Use `freesync drive mount --backend direct` to open the configured provider regardless of the default connection. Use `freesync drive mount --backend managed --server URL --drive NAME --email ADDRESS` for a one-off managed connection.

Run `make setup` or `./freesync drive setup` and choose a provider. Use an existing bucket, container, server directory, or Cloudinary account.

| Enter at the prompt | What you need |
| --- | --- |
| `s3` | Bucket name, signing region, access key ID, secret access key, optional session token, and optional endpoint URL. FreeSync saves the credentials in the system credential store. Leave the endpoint blank for Amazon S3. For Cloudflare R2, use the S3 API endpoint shown in Cloudflare and signing region `auto`. Explicit endpoints use path-style addressing. Writable mounts require conditional writes and multipart uploads. |
| `azure-blob` | HTTPS storage account URL and container name. Sign in using an identity available to the [Azure default credential chain](https://learn.microsoft.com/en-us/azure/storage/blobs/storage-blob-go-get-started). |
| `sftp` | Server address including its port, SSH username, absolute remote directory, and a local private-key path. FreeSync defaults to `~/.ssh/known_hosts` for host verification. |
| `cloudinary` | Cloud name, API key, and API secret. The terminal hides the secret during entry. FreeSync saves it in the local, unencrypted `storage.json` settings file, which it creates with owner-only permissions on Unix. |

Setup verifies that it can list the root before saving. Run `freesync drive list` to list the configured drive, `freesync drive list --folder documents` to list one folder, or add `--recursive` to include descendants. Direct and managed listings fetch fresh metadata by default. Pass `--metadata-ttl 5s` to reuse a recent listing from the local catalog.

## Mount and eject the drive on macOS

Run `make mount` from the checkout, or invoke your macFUSE-enabled binary directly:

```sh
./freesync drive mount
```

In Finder, press **Shift–Command–G**, enter `~/FreeSync`, and press Return. FreeSync creates this mount location if needed. If it already exists, it must be an empty directory. Keep the mount command running while you use the drive. Eject the volume in Finder or press **Ctrl+C** in the terminal when you're done.

The default mount is read-only. A separate local sync folder is unnecessary. Live mount behavior and provider access still need end-to-end verification, including whether Cloudinary serves partial content for authenticated raw assets.

## Native writable mounts

Connect an S3 bucket or Azure Blob container with `freesync drive setup`, then use the mount-enabled build for your platform:

```sh
freesync drive mount --write
```

On macOS or Linux, `make mount-write` builds and runs the same command. For Azure or S3, the connection needs permission to list, read, write, and delete files. SFTP and Cloudinary currently use read-only mounts. Writable S3, Azure Blob, and self-hosted managed mounts support symbolic links. Relative targets are stored as written and resolve from the directory containing the link. For managed drives, update both the server and the mount client to use this feature.

FreeSync stores queue metadata in the database selected by `freesync setup`. SQLite, PostgreSQL, and MySQL all work. A drive-only setup without saved database settings uses the default SQLite database. Staged file contents stay on the machine that edited them, even with a shared database.

FreeSync resumes queued operations when you remount the same storage connection using the same database. Let pending operations finish before switching databases. If the database becomes unavailable while recording a change, FreeSync keeps the local data. Restore the database connection and remount to reconcile the queue. A successful save means FreeSync accepted the local change. FreeSync also attempts a local checkpoint of changed files that are still open about every 15 seconds. After an interrupted mount, download recovered drafts from the dashboard's **Activity** page or use the local spool paths printed by the mount. Recovered drafts never upload automatically. Once an app successfully saves or closes a file, FreeSync retires the checkpoint for that edit. Checkpoints share the write spool's disk budget. The CLI accepts `--write-spool-bytes` for both direct and managed mounts. It can take longer for the upload to reach storage. If the remote file changes before a queued save commits, FreeSync keeps the local copy and prints its location. Pending files and conflicts live under `freesync/writes` in your OS configuration directory. Keep this directory while uploads are pending. FreeSync does not enable cloud versioning.

S3 Express supports atomic file rename, and Azure Data Lake accounts with a hierarchical namespace support native path rename. On flat object stores, FreeSync copies the planned objects before deleting sources and can resume from the local write journal. When server-side copy is unavailable, it stages one file at a time on local disk and uploads it to the destination. Other clients can observe intermediate keys. Directory renames can replace an explicit empty directory.

For a custom S3 endpoint, set `conditionalCopyMoves` to `true` in the S3 section of `storage.json` only if the endpoint enforces source copy conditions, destination conditions on copy and multipart completion, and conditional deletion. Support for the S3 API alone does not establish these guarantees.

S3 conditional saves use up to four concurrent parts for uploads starting at 64 MiB. Small edits to existing S3 and Azure block blobs can copy unchanged ranges at the provider and publish against the original revision. Configure an S3 lifecycle rule to abort incomplete multipart uploads left behind if a client exits before it can clean up. [S3 upload limits](https://docs.aws.amazon.com/AmazonS3/latest/userguide/upload-objects.html)

## Deferred writable mounts

Writable direct and managed mounts use automatic deferred sync, including self-hosted managed drives. From the CLI, use `freesync drive mount --write`. From a managed dashboard, **Mount on this computer** preselects editing for drives you can write to. Open projects and files in your usual apps. FreeSync uploads closed changes after a short settling period, while open files and changes to other paths can continue. The dashboard shows whether cloud sync is pending, uploading, complete, or needs attention.

From a project folder on a writable drive mounted through the local dashboard, run `freesync run -- pnpm install`. The command runs in your terminal, where you can see its output and answer prompts as usual. FreeSync pauses new uploads from the mount while tracked commands run. You can keep editing, moving, and deleting files locally. Once the last command exits, FreeSync queues eligible closed changes for upload together. Changes related to a failed command stay local until a successful retry. Uploads already in flight can finish. For a custom dashboard port, pass `--port PORT` before `--`.

Edits, deletes, and renames on a deferred mount can continue while an older snapshot uploads. The local view updates when the change is journaled. Dependent changes publish against the preceding commit’s verified cloud revision. Update self-hosted servers and mount clients together so managed drives can verify those commits.

Open **Activity** to check sync status and download recovered drafts. The managed dashboard links to the local Activity table on the computer running the mount. If the drive has recorded operations, you can also stop running ones, restart failed or stopped ones, or delete records once their staged changes are resolved.

Use `freesync drive mount --hold` for manual publication. If you have pending uploads from a legacy writable mount, drain that queue with `freesync drive mount --immediate` before using deferred sync.

Remount in the same mode to recover staged changes. Use `--hold` to resume a mount created by an older version where `--deferred` required manual publication. Paths involved in publication may be busy until their queued operations finish. Changes in a batch commit individually, so other clients can see a partial batch on either backend.

## Mount cache, refresh, and upload status

Set cache lifetimes when starting the mount:

```sh
freesync drive mount --data-ttl 30s --metadata-ttl 10s
```

For Cloudinary, add `--cloudinary-fallback-bytes 268435456` to allow a full download when the provider ignores a range request. The mount stores one complete asset revision at a time in a private temporary directory, bounded by the specified byte limit. The fallback is disabled by default. A normal unmount removes the temporary files.

The in-memory data cache defaults to 30 seconds and the directory and file metadata cache defaults to 5 seconds. Mounts also keep up to 512 MiB of revisioned file blocks and an expiring metadata catalog in a private SQLite cache per connection. Sequential reads prefetch the next block and large reads fetch up to four ranges concurrently. Pass `--disk-cache=false` to disable persistence. Pass `--data-ttl 0 --metadata-ttl 0 --disk-cache=false` to disable the read caches. These settings also work with `--write`.

In the terminal running the mount, type `refresh` and press Enter to clear both caches. Refresh or reopen the directory in your file manager to fetch the current listing. Reopen an already open file to read a new remote revision.

On writable mounts, the terminal reports uploads as pending, uploading, committed, conflicted, or pending retry. A committed message means the provider operation completed and FreeSync recorded completion. If an upload conflicts, the terminal also prints where the staged copy was retained.

Type `status` in the mount terminal to see open writers, queued and blocked writes, and cumulative remote directory request timings. On a writable mount, type `wait-sync` after your application finishes to wait until the mount reports `synced` or `needs attention`. Wait for writable handles to close before expecting `synced`. The result describes this mount at the time it was checked.

Direct writable CLI mounts default to an 8 GiB write spool budget. Set `--write-spool-bytes` to change it, or pass `0` to disable the budget. The budget covers logical file payload bytes in open drafts, queued uploads, retained edits, and move scratch files. The database and read cache have separate storage usage. Writes that cannot reserve space fail with a disk-full error. Confirmed uploads free their staged data, while conflicts and retained edits continue to count until removed and the drive is remounted.

Managed mounts negotiate chunks for full-file uploads over 2 MiB when the server supports it. A replacement can reuse chunks from the current revision of the destination file. The mount reports bytes sent and total payload bytes at roughly 10% intervals. For a negotiated upload, those counts cover the missing chunks. Wait for `committed` to confirm the new revision is published.

## Self-host a managed drive

A FreeSync server provides per-drive sharing and revision checks. It stores metadata and permissions in SQLite, PostgreSQL, or MySQL and uses the existing storage service for file contents. Run one server per managed database and configure a dedicated bucket, container, or storage root with `freesync drive setup`. The server stores internal objects under `.freesync-managed/`.

Run `freesync drive serve`. SQLite is the default. To use PostgreSQL or MySQL, pass `--db-type postgres` or `--db-type mysql` and `--db CONNECTION_STRING` to `serve` and `restore`. The server listens on loopback by default. If you enable sharing in the local dashboard, FreeSync saves the configuration and resumes sharing the next time that dashboard starts. Disable sharing to keep it off across restarts. An encrypted SSH private key can require its passphrase again after restart. To connect from other computers, put it behind an HTTPS reverse proxy that preserves the public Host header and pass `--server https://drive.example.com` to client commands.

Users sign up with a full name, email address, and password. The account that creates a drive owns it and can invite registered users, set their read or write access, and revoke access. An invitee signs in to accept the invitation.

```sh
freesync drive signup --name "Alice Owner" --email alice@example.com
freesync drive create --drive team --email alice@example.com
freesync drive invite --drive team --email alice@example.com --member bob@example.com --write
freesync drive accept --drive team --email bob@example.com
freesync drive mount --backend managed --drive team --email bob@example.com --write
```

Bob must sign up before Alice invites him. FreeSync prompts for the password in the terminal. For read-only access, omit `--write` from both `invite` and `mount`. To revoke Bob's access, Alice runs `freesync drive revoke --drive team --email alice@example.com --member bob@example.com`.

Email addresses identify accounts on this server. The server does not send email verification messages or invitations. In the shared-drive dashboard, owners can create a single-use invite link for a specific email address and send it themselves. The recipient can create an account before accepting. Links expire after seven days and are not carried into a restored server.

Writable managed mounts can create and remove empty directories and rename directory trees to unused paths or over empty directories. A rename moves current files in a single metadata transaction. Retained versions stay at their original paths.

The mount reports pending, committed, and conflicted saves in its terminal. If two users edit the same revision, the first commit becomes the current file and FreeSync prints the location of the other user's staged copy. Copy that staged file before resolving the conflict. The server checks revisions inside the publication transaction with file history off. Separate drives can publish concurrently.

### Browser API

Serve the web client and API from the same HTTPS origin. Send JSON to `POST /auth/signup` with `fullName`, `email`, and `password`, then to `POST /auth/login` with `email` and `password`. Login sets an HTTP-only session cookie. Use `GET /auth/me` to load the signed-in account and `POST /auth/logout` to end the session.

`GET /drives` lists owned drives, accepted access, and pending invitations for the account. Use `POST /drives/{drive}/create` to create a drive, `POST /drives/{drive}/accept` to accept an invitation, and `GET /drives/{drive}/members` to list its members as the owner. The owner can invite with `POST /drives/{drive}/invite?email=...&write=true`, grant immediate access with `POST /drives/{drive}/grant?email=...&write=true`, and remove access or a pending invitation with `POST /drives/{drive}/revoke?email=...`. Omit `write=true` for read-only access.

### Optional file history

History starts off for every managed drive. Owners can enable it with `PUT /drives/{drive}/history` and a JSON body such as `{"enabled":true,"maxAgeDays":30,"maxVersions":5}`. Both limits must be positive. Age starts when a file revision is replaced or deleted. The version limit applies per path and counts superseded revisions. To disable history and release all retained versions, send `{"enabled":false}`.

- Owners can call `GET /drives/{drive}/history` to read settings, `retainedVersions`, and `retainedBytes`. The byte count is the logical size of the retained objects. Provider versioning, soft delete, and retention policies can keep deleted data billable.
- Accepted members can call `GET /drives/{drive}/versions?path=report.txt` for retained revisions, newest first. Deleted paths can still have retained revisions.
- Members with write access can call `POST /drives/{drive}/restore?path=report.txt&version=RETAINED&revision=CURRENT`. Pass the current revision to avoid overwriting a concurrent edit, or omit `revision` to restore a deleted path. A successful restore creates a new revision. A stale current revision returns HTTP 409.

FreeSync expires old versions in the background and retries failed storage deletions. It reuses a reference index for unchanged chunk manifests and sweeps unreferenced chunks in hash partitions. Managed backups include the history settings and retained contents. Member exports contain current files.

### Export and recovery

A member can run `freesync drive export --drive team --email bob@example.com --file team.tar` to download a tar archive of ordinary files. On the hosting machine, use **Generate backup token** in the running server’s dashboard to download it, or run `freesync drive backup-token` with the same database flags as `freesync drive serve` to display it. Save the token securely. Generating another token invalidates the previous one. The server stores only the token hash. Paste the token value at the hidden prompt when running a backup. An administrator can run `freesync drive backup --file server.tar` to save all drives, current file contents, and managed-drive metadata, including accounts, password hashes, ownership, permissions, and invitations. Users sign in again after restore. The backup format works across all three database engines. The server protects the snapshot against concurrent writes while streaming it.

On a fresh server, configure an empty storage backend and run `freesync drive restore --db /path/to/managed.sqlite --file server.tar` with a database that has no managed drives or accounts. For PostgreSQL and MySQL, create the database first and pass its connection string instead of a file path. Start the server with `freesync drive serve --db /path/to/managed.sqlite` and its configured admin token. Member email addresses and passwords continue working with the restored database. Preserve client spool files separately if they contain pending or conflicted edits.
