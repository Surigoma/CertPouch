# Fetching the DNS inventory from Google Sheets

[日本語](sheets-fetch.md)

`certpouch dns fetch` reads the DNS inventory, in its existing format, through the Google Sheets API and updates a JSON snapshot.

- Authentication uses `golang.org/x/oauth2/google`, and ranges are fetched with `google.golang.org/api/sheets/v4`. See the [official Sheets client](https://pkg.go.dev/google.golang.org/api/sheets/v4).
- The command updates the local cache. A distribution server configured to read that cache can apply the new inventory to authorization on its next refresh.
- When issuance follows every inventory name, use `pipeline --once` or `pipeline --watch` to fetch and confirm DNS activation before replacing the cache. `dns fetch --status` remains available. See [automated DNS synchronization](dns-sync.en.md#automated-operation-from-sheets).

## Configuration

Set the following in the [server configuration example](../configs/server.example.yaml).

| Key | Meaning |
| --- | --- |
| `inventory.cache_file` | Where the cache is written |
| `inventory.sheets.spreadsheet_id` | The spreadsheet ID |
| `inventory.sheets.ranges` | Ranges per sheet. Give the sheet name and the cell range without the header row, such as `'Example inventory'!A2:G256`. See the [DNS inventory example](dns-inventory.en.md#inventory-example) |
| `inventory.sheets.credentials_file` | The service account's JSON file |

**Protecting the credentials**

- Give the service account only view access to the spreadsheet. See [service account authentication](https://developers.google.com/identity/protocols/oauth2/service-account).
- Make the JSON file 0600 and readable only by the fetching user.
- The fetch command uses a read-only OAuth scope and never prints the service account JSON or response bodies in errors.

## Fetch

```sh
certpouch dns fetch --config /etc/certpouch/server.yaml
```

1. Checks the sheet ID, every configured range and their order, the column count, and the inventory contents.
2. Only if the checks pass, replaces the cache on Linux. The cache stores the verified API response, formatted as JSON.
3. Records the last success time and the cache's SHA-256 in `cache.json.freshness.json`. If the contents are unchanged, only the record is updated.
4. Prints only whether the cache changed and the number of names.

In these cases, the previous cache and last success time stay:

- A fetch failure
- A missing range
- An invalid inventory
- A snapshot in which every name is empty

## Check the state

```sh
certpouch dns fetch --status --config /etc/certpouch/server.yaml
```

`--status` returns the last success time and the cache state as JSON, without contacting Google or reading the service account. With a setting such as `inventory.max_age: "45m"`, it also checks the expiry.

| State | Exit code |
| --- | --- |
| `verified` | 0 |
| `stale`, `untracked`, `missing`, `invalid` | 1 |
| Configuration error | 2 |

## Cache permissions

- Create the cache's parent directory in advance and give the fetching user traverse and write permission.
- If you reuse an existing cache, make it owned by the fetching user.
- If the distribution server runs as a different user, give both users a shared group, traverse permission on the parent directory, and 0640 on the file.
- A newly created file is 0600 by default. The mode and group of an existing file are kept on update.
- Keep a single writer for the cache.

## Lock files

| File | Role | Note |
| --- | --- | --- |
| `cache.json.fetch-guard` | Exclusive lock while fetching. Released when the process exits | Do not remove it while running |
| `cache.json.commit-lock` | Keeps freshness-checking reads from overlapping with the replacement of the two files | Keep it while running |
| `cache.json.fetch-lock` (old versions) | The lock directory of older versions | Does not block fetching by the new binary |

- Stop synchronization and fetching by the old version before switching to a new binary.
- Existing caches and fetch records can be read as they are. Once both readers and writers are updated to versions that support `commit-lock`, they verify correctly even when running concurrently.
- If the two files disagree, for example after an abnormal exit while saving, the next successful fetch resolves it.

## Scheduled fetch

The [fetch service](../configs/systemd/certpouch-sheets-fetch.service) and [timer](../configs/systemd/certpouch-sheets-fetch.timer) fetch every 15 minutes.

1. Create a dedicated `certpouch-sheets` user and align the cache location and permissions.
2. Check that a manual fetch succeeds.
3. Install and enable the units.

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now certpouch-sheets-fetch.timer
   ```

When every inventory name is issued (`certificates.targets` omitted), do not use this timer; use `pipeline --watch` instead. See [certificate renewal](certificate-renewal.en.md).

## After fetching

- To build zones from the new inventory, see [DNS zone generation and activation](dns-sync.en.md). Review the candidates from the fetched cache before applying DNS changes.
- The distribution server rereads the inventory every `distribution.refresh_interval` and applies it to authorization. See [inventory settings for the distribution server](dns-inventory.en.md).
