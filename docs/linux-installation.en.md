# Linux installation and removal

[日本語](linux-installation.md)

Each release archive contains the Linux binary, `install.sh`, and `uninstall.sh`.

- The installer places only the binary.
- It does not touch configuration, credentials, certificates, state, service accounts, or systemd units.
- Initial configuration and the choice of units depend on the host's role, so do them after installation by following the relevant guide.

## Install

Check the archive's SHA-256, extract it, and run the installer from the extracted directory.

```sh
sudo ./install.sh
```

The default locations are:

| Item | Location |
| --- | --- |
| Binary | `/usr/local/bin/certpouch` |
| Management metadata and uninstaller | `/usr/local/share/certpouch/` |

To install under a different prefix, give an absolute path.

```sh
sudo ./install.sh --prefix /opt/certpouch
```

- The installer does not overwrite a file of the same name that it does not manage. Use `--replace` only when you intend to replace an existing file.
- Running it again over a managed binary is treated as an update.

After installation, continue according to the host's role.

| Role | Guide |
| --- | --- |
| Distribution server | [Publishing certificates on the server](server-publication.en.md) |
| Pull client | [Deployment on the client](client-deployment.en.md) |
| DNS management | [DNS zone generation and activation](dns-sync.en.md) |
| Sheets fetch | [Fetching from Sheets](sheets-fetch.en.md) |

## Update a standalone binary from GitHub Releases

On Linux amd64 and arm64, a standalone binary placed from a stable release that supports `update` can update itself in place. Example for a binary in the home directory:

```sh
~/certpouch/certpouch --version
~/certpouch/certpouch update --check
~/certpouch/certpouch update
```

- If a newer stable release is published, it downloads the matching archive over HTTPS, checks it against `SHA256SUMS` and the executable's version, and then switches.
- No GitHub token is needed.
- The executable and its parent directory must be owned by the updating user and not writable by other users.
- A binary installed with `install.sh` updates with the same command, as described in the next section.

### Update a binary installed with install.sh

```sh
sudo certpouch update --check
sudo certpouch update
```

- The command verifies the management metadata (`share/certpouch/install-manifest`) and updates only if the recorded SHA-256 matches the current binary. If it does not match, for example because the binary was replaced by hand, the update is refused; reinstall with `install.sh`.
- Along with the binary, it updates the SHA-256 in the metadata and the bundled `uninstall.sh` to the new version. If updating the metadata fails, it restores the original binary.
- The previous binary is kept as `bin/certpouch.previous`. To go back, reinstall with `install.sh` from the previous release archive instead of using `mv`, so that the metadata stays consistent.
- `uninstall.sh` also removes `certpouch.previous` and the update lock file.

### Update daily

Copy `configs/systemd/certpouch-update.service` and `certpouch-update.timer` to `~/.config/systemd/user/`. If the binary lives elsewhere, adjust the service's `ExecStart`.

```sh
systemctl --user daemon-reload
systemctl --user enable --now certpouch-update.timer
systemctl --user list-timers certpouch-update.timer
```

- The timer runs while the user's systemd manager is running.
- The updated binary is used from the next start. The update touches no configuration, cache, or certificates and restarts no running service.
- Check the log with `journalctl --user -u certpouch-update.service`.

### Go back to the previous binary

Stop the timer and make sure the update service is not running, then restore the previous binary.

```sh
systemctl --user disable --now certpouch-update.timer
mv -T -- ~/certpouch/certpouch.previous ~/certpouch/certpouch
```

## Uninstall

Remove the default installation:

```sh
sudo /usr/local/share/certpouch/uninstall.sh
```

If you installed with `--prefix`, pass the same value when removing.

```sh
sudo /opt/certpouch/share/certpouch/uninstall.sh --prefix /opt/certpouch
```

- Before removal, the binary's SHA-256 is checked against the metadata. If the binary changed after installation, removal is refused.
- Use `--force` only after you have checked what will be removed.

The uninstaller does not remove:

- Configuration, credentials, and certificates
- Published and deployed generations, and DNS caches
- systemd units and service accounts

An administrator removes units that are no longer needed, after stopping and disabling them. To delete operational data, check the backups and the target paths, then remove each item individually.
