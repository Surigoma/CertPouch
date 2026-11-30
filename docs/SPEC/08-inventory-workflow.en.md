# Target specification: synchronizing DNS and certificates from the inventory

[日本語](08-inventory-workflow.md)

This chapter is the implementation target that details the [target scope of the overall specification](../../SPEC.md#target-scope). For the commands available today, see [architecture and CLI](01-scope-architecture.en.md); for the current scope, see [the end of this chapter](#current-implementation).

## Inventory and configuration

- The routine entries are only the host name, IP address, and optional aliases.
- Adding a host never requires an issuance flag or per-certificate YAML.
- Server-side synchronization, NSD, and the shared issuance policy are managed in `server.yaml`.
- The receiving side's server, targets, and optional post-deployment actions are managed in `client.yaml`.
- The existing CA is used, and only the issuance process can read the CA private key.

## Preparing zones at startup

| Change | How it takes effect |
| --- | --- |
| Adding or changing an IP range | The administrator edits the range settings and restarts CertPouch. At startup, the NSD zones for the managed ranges are prepared |
| Adding, changing, or removing hosts within registered ranges | The running periodic synchronization updates records in the prepared zones. No restart is needed |

## Synchronization order

List one or more A1-notation ranges of the same spreadsheet in `inventory.sheets.ranges`. Different tabs, or different ranges of the same tab, are read together and validated as one inventory.

```yaml
inventory:
  sheets:
    spreadsheet_id: "REPLACE_WITH_ID"
    ranges:
      - "'Servers'!A2:G256"
      - "'Containers'!A2:G128"
    credentials_file: "/etc/certpouch/secrets/sheets.json"
  poll_interval: 3m
```

1. **Fetch:** Read Sheets at the configured interval and validate the inventory. Changes should normally be reflected within a few minutes. Respect API quotas and back off on rate-limit responses and transient failures.
2. **DNS activation:** Generate DNS candidates from the validated inventory and confirm activation in NSD. A candidate that failed fetching, validation, or activation is never the basis for issuing, renewing, or stopping retrieval of certificates.
3. **Certificates:** Based on the inventory whose DNS activation was confirmed, issue and renew per-name certificates and make them available after verification. Even in synchronizations without DNS changes, check expiry according to the shared policy.

If only certificate issuance fails after DNS activation, keep the activated DNS. Retry issuance for that name at the next scheduled synchronization, even if DNS has no differences.

### Handling the inventory

- A correctly fetched and validated inventory is synchronized with no limit on the number of removals or replacements.
- If a requested range in the response is empty, its entries are treated as removed.
- Sheets API failures and missing ranges in the response are synchronization failures.
- A webhook is a future entry point that starts the same synchronization sooner. The initial scope triggers synchronization by periodic polling.

### Current automated synchronization

1. Save the fetched inventory and fetch record to temporary files, then update NSD.
2. After activation is confirmed, publish the inventory and derive the issuance targets from it.
3. The distribution server updates its publication list and authorization from the same loaded inventory.

- Switching NSD and switching files are separate operations. If saving the cache fails after NSD activation, the next synchronization retries.
- The distribution server uses the startup configuration, credentials, and trust CAs for periodic loads.
- Reads that verify the inventory's freshness wait until the replacement of the inventory and the fetch record completes. If the two disagree because of corruption or an abnormal exit during saving, distribution stops until a matching pair is fetched again.

## Per-name issuance and distribution

Even when `web01.example.internal` and its alias `portal.example.internal` point to the same IP, each name gets its own certificate and private key. A consuming service can fetch only the certificates of the names it needs.

- Registration in the inventory decides what is issued.
- Retrieval over HTTPS requires client authentication in every mode.
- The receiving side can optionally configure a service action or local command after deployment.

### Per-client retrieval restrictions

The server configuration selects a retrieval restriction for each client. The modes below belong to the target specification; for the current configuration keys, see the [configuration specification](02-configuration.en.md).

| Mode | What an authenticated client can fetch |
| --- | --- |
| Inventory IP match (default) | Names whose inventory IP matches the source IP |
| Name allowlist | Names explicitly listed in the allowlist |
| Inventory IP match and name allowlist | Names that meet both conditions |
| No additional restriction (explicit) | Every name currently distributed |

- Without a mode, inventory IP match applies.
- Invalid modes and incomplete allowlists are configuration errors.
- Restrictions apply to list, metadata, and download alike.
- Names whose distribution has stopped are excluded from new retrieval in every mode, including no additional restriction.

## Removal

- When a name disappears from the inventory, new retrieval and automatic renewal of that name stop after the removal is confirmed in NSD.
- Certificates already received can be used until they expire.
- Immediate responses, such as after a key compromise, are separate from removal through inventory synchronization.
- When the inventory decides what is issued, exceptions keyed by removed certificate names, and permissions for removed exception hosts, are disabled. Valid names in the same configuration continue to be processed.
- The format of names in exceptions and their combination with modes are validated when the configuration is loaded.

## Acceptance criteria for the implementation

**Zones and synchronization**

- Adding an IP range to the configuration and restarting prepares the corresponding zones. Records within registered ranges can then be updated without restarting.
- If only certificate issuance fails after DNS activation, the served DNS stays and the next synchronization retries issuance for that name.
- A valid inventory with many removals or replacements never stops synchronization because of the count alone.
- Failed Sheets fetches and failed NSD activations are never treated as removals from the inventory or as successful activations.

**Issuance and retrieval**

- Adding one row reflects the host name and aliases in DNS, and certificates with separate keys can be fetched without any per-host YAML edit.
- Even with a shared IP, unauthenticated clients and clients without permission for the requested name cannot fetch it.
- With inventory IP match and an allowlist combined, a request that meets only one of them is denied. Even with no additional restriction explicitly selected, unauthenticated requests are rejected.

**Removal**

- Removing only an alias stops new retrieval and renewal of that alias after NSD activation, while the original host name can still be fetched and renewed.

## Current implementation

- `pipeline --once` synchronizes once, and `pipeline --watch` polls periodically. Webhook triggering is a future extension.
- The [configuration example](../../configs/server.example.yaml) can set up zone preparation at startup with the dedicated NSD include, and issuance from the inventory.
- Exclusion from distribution takes effect through the distribution server's periodic reread.

For the current procedures, see [DNS synchronization](../dns-sync.en.md) and [certificate renewal](../certificate-renewal.en.md).
