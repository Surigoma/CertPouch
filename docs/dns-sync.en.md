# NSD zone generation and activation

[日本語](dns-sync.md)

This guide generates NSD zones from the DNS inventory, validates them, and applies them. Choose the style that fits your operation.

| Operation | Commands | Suited for |
| --- | --- | --- |
| [Automated](#automated-operation-from-sheets) | `pipeline --watch` | Applying Sheets changes to DNS and certificates periodically. Required when `certificates.targets` is omitted and every inventory name is issued |
| [Manual](#applying-manually) | `pipeline`, `dns diff`, `pipeline --apply` | Reviewing differences before applying. For setups that fix names with `targets`, or that issue no certificates |
| [Individual commands](#generating-candidates) | `dns sync`, `dns diff`, `dns apply` | Initial registration, comparison before migration, and fine-grained control |

## Automated operation from Sheets

Configure issuance and prepare the dedicated NSD include below, or complete the [initial registration](#initial-registration) when retaining existing zone definitions. Then run the periodic synchronization:

```sh
certpouch pipeline --watch --config /etc/certpouch/server.yaml
```

1. Fetches the inventory from Sheets every `inventory.poll_interval` (default `3m`), backing off after failures.
2. Activates the zones in NSD, confirms the SOA, and then updates the inventory cache.
3. Issues and renews certificates. If issuance fails, the DNS being served stays.

Use `pipeline --once` with the same configuration to run a single synchronization. For DNS-only operation, use the manual workflow below.

### Preparing zones at startup

Use the [configuration example](../configs/server.example.yaml).

1. Add `include: "/etc/nsd/certpouch-zones.conf"` to the NSD configuration.
2. Create that dedicated file with `# Managed by CertPouch` as its first line. The definitions of managed zones are collected in this file.
3. List the IPv4 /24 reverse zones you use in `dns.zones.reverse_zones`.

- At startup, CertPouch switches the dedicated file and the managed generation, then runs `nsd-checkconf`, `nsd-control reconfig`, and SOA comparison.
- To change the ranges, edit this list and restart the synchronization process.
- To take over zones that NSD already serves, check the current SOA and records before the initial registration of the managed generation.

> [!WARNING]
> Zone definitions in the dedicated file do not carry over `notify` and `provide-xfr` from existing definitions. Switching to the dedicated file in an environment with secondaries stops notifications and zone transfers to them. In that case, keep the existing `zone:` definitions, point only `zonefile:` at `/var/lib/certpouch/nsd-zones/current/<zone name>.zone`, and do not set `dns.nsd.include_file`. Switch with the [initial registration](#initial-registration) steps.

- Set `dns.nsd.dns_address` to the address and port of the authoritative NSD. If a resolver runs on port 53 of the same host, using port 53 makes the SOA comparison meaningless.
- When keeping existing zone definitions, confirm that NSD serves the initialized managed generation before starting the synchronization process.
- If rollback also fails, check `.dns-apply-lock/startup-recovery` in the managed directory.

### Running as a service

You can use the [pipeline systemd unit](../configs/systemd/certpouch-pipeline.service).

- Do not run separate fetch or renewal timers against the same configuration.
- If the synchronization process and the distribution server run as different users, prepare a cache owned by the synchronization user and readable by the distribution group (0640) in advance.
- Start the distribution server after the first synchronization succeeds.
- Let the distribution server user read the TLS key, token hashes, and publication store. Only the synchronization user should read the signing CA's private key.

### Inventory expiry

The [configuration example](../configs/server.example.yaml) sets `inventory.max_age: "30m"`. Past the limit, the distribution API's health returns 503 and new retrievals are rejected. `last_successful_fetch` shows when the last inventory whose DNS activation was confirmed was fetched.

```sh
certpouch dns fetch --status --config /etc/certpouch/server.yaml
```

## Applying manually

The staging command uses `dns fetch` and commits the cache before you review or apply the candidate. Distribution authorization can pick up that cache while NSD still serves the previous records. When issuance follows every inventory name, use `pipeline --once` or `pipeline --watch` to confirm DNS activation before committing the cache.

```sh
certpouch pipeline --config /etc/certpouch/server.yaml
certpouch dns diff --zone-dir /var/lib/certpouch/nsd-zones --candidate /absolute/path/to/candidate
certpouch pipeline --config /etc/certpouch/server.yaml --apply /absolute/path/to/candidate
certpouch cert renew --config /etc/certpouch/server.yaml
```

1. `pipeline` reads Sheets and prints the path of a validated candidate.
2. `dns diff` shows the differences.
3. `pipeline --apply` with that path applies the candidate.
4. Run certificate issuance and publication separately after activation succeeds.

## Generating candidates

`certpouch dns sync` generates candidate zones from a Google Sheets cache or from CSV files exported per sheet.

- You can update the cache with [`dns fetch`](sheets-fetch.en.md).
- In the [server configuration example](../configs/server.example.yaml), set the inventory path, forward zone name, SOA, name servers, and TTL.
- For CSV, replace `inventory.cache_file` with `inventory.csv_files: ["/path/to/export.csv"]`. With several files, the initial prefix resets for each sheet.

```sh
certpouch dns sync --config /etc/certpouch/server.yaml --dry-run
certpouch dns sync --config /etc/certpouch/server.yaml --serial 2026112801 \
  --stage-dir /var/lib/certpouch/dns-staging
```

| Option | Behavior |
| --- | --- |
| `--dry-run` | Prints the zone candidates to standard output |
| `--stage-dir` | Takes an absolute path created in advance. Writes each zone file to a new candidate directory and prints the directory once every `nsd-checkzone` succeeds |

Generation never replaces live zones or reloads NSD.

### Generated records

- A records come from the inventory's IPv4 addresses, and PTR records go into the /24 reverse zone of each address. Aliases of the same IP each become PTR candidates too.
- The generator supports IPv6 AAAA records, but the current cache format is IPv4 only, and IPv6 reverse zones are not supported.
- Listing the managed IPv4 reverse zones in `dns.zones.reverse_zones` (for example `reverse_zones: ["2.0.192.in-addr.arpa"]`) keeps them in the candidate even with zero PTR records. An inventory that needs an IPv4 reverse zone outside the list makes generation fail.
- Standalone `dns sync` rejects an empty inventory. With an explicit `dns.zones.reverse_zones` list, the automated pipeline can apply an empty inventory and keep the configured zones and static records.
- A host name outside the zone or an in-zone name server without an address is an error.

### Choosing the serial

Choose exactly one source for the serial. Comparison and wraparound follow [RFC 1982](https://www.rfc-editor.org/rfc/rfc1982.html).

| Option | When | Behavior |
| --- | --- | --- |
| `--serial N` | First candidate | Uses the same value for every candidate zone. `N` must be newer than the serial NSD serves now (the example uses a date format) |
| `--serial-from DIR` | After the first activation | Increments the serial of each zone in `current` of the managed directory by one |
| `--serial-from-baseline PATH` | Before NSD registration, regenerating from a staged candidate as the baseline | Increments the serial of each baseline zone by one |
| `dns.zones.previous_serials` in the configuration | Individual runs before managed generations exist | List the current SOA serial per zone, and CertPouch checks that `dns.zones.serial` is newer. Without `dns.zones.serial`, each zone's serial is incremented by one |
| None | `--dry-run` only | Shows serial 1 |

After initialization, `--serial-from` or `pipeline` advances the serial from the current generation in `dns.nsd.zone_dir`, so no serial is needed in the configuration.

```sh
certpouch dns sync --config /etc/certpouch/server.yaml \
  --serial-from /var/lib/certpouch/nsd-zones \
  --stage-dir /var/lib/certpouch/dns-staging
```

- Generation is refused if the set of zones differs between the candidate and the managed zones.
- At activation, the serials are also compared with the SOA that NSD returns. Zones without record changes keep their current serial.
- `--serial-from-baseline` cannot be combined with `--serial` or with `dns.zones.serial` or `dns.zones.previous_serials` in the configuration. To add a zone that the baseline lacks, use `--serial N` instead.

## Adding static records

`dns.zones.static_records` adds fixed records that are not in the inventory. This example adds an alias and a TXT record to the forward zone, and a fixed PTR record to a generated reverse zone.

```yaml
static_records:
  - {owner: "www.example.internal.", type: "CNAME", value: "app.example.internal."}
  - {owner: "_policy.example.internal.", type: "TXT", value: "status=active"}
  - {zone: "2.0.192.in-addr.arpa", owner: "53.2.0.192.in-addr.arpa.", type: "PTR", value: "ns.example.internal."}
```

| Key | Rule |
| --- | --- |
| `zone` | Defaults to the forward zone |
| `owner` | A fully qualified name, or `@` for the zone apex |
| `type` | A, AAAA, CNAME, MX, TXT, or PTR. MX requires `priority` |
| TXT value | Printable ASCII up to 255 bytes, without quotes, backslashes, or dollar signs |

- A relative `owner` gets the zone name appended. Writing the apex as `example.internal` (without a trailing dot) yields `example.internal.example.internal.`, so use `@` or a name with a trailing dot. If a diff shows the apex A or AAAA records being removed and an unfamiliar name being added, suspect this first.
- To get a PTR for a static A record, add the PTR explicitly.
- Conflicts between a CNAME and other records, multiple different targets, and loops are errors.
- Existing zone files cannot be imported as they are. Before migrating, move the static records you need into the configuration and compare the existing zones with the generated ones.

## Comparing candidates

On Linux, candidates saved in the CertPouch format can be compared even before the initial NSD registration. Give the absolute paths of directories printed by `dns sync --stage-dir` as the baseline and the candidate. Added and removed zones and records are shown as JSON.

```sh
certpouch dns diff --baseline /var/lib/certpouch/staging/old \
  --candidate /var/lib/certpouch/staging/new
```

## Applying to NSD

The apply command uses a dedicated management directory on Linux. Adding or removing zones is configured separately in NSD.

### Initial registration

1. Compare the candidate with existing zone definitions and static records. Also compare it with the records and SOA serials NSD serves now.
2. Create the first candidate with `dns sync --stage-dir DIR --serial N`. To migrate while keeping the existing records and serials, use a baseline candidate built from the current zones and review the differences with `dns diff --baseline`.
3. Register the first candidate in an empty management directory. Initial registration does not contact NSD.

   ```sh
   certpouch dns apply --initialize \
     --candidate /var/lib/certpouch/dns-staging/certpouch-zones-12345 \
     --zone-dir /var/lib/certpouch/nsd-zones
   ```

4. Point each NSD zone definition at `/var/lib/certpouch/nsd-zones/current/<zone name>.zone`.
5. Give the NSD user traverse permission on the management directory and read permission on the files. In applied generations, zone files are 0640 and generation directories 0750. If you apply as a user other than NSD's, set a shared group and setgid on the management directory so that the group is inherited.
6. Enable remote control and confirm that NSD serves the first generation.

**When switching the NSD configuration**

- Back up `nsd.conf` and the include before the change, and check the differences in advance, for example with `patch --dry-run`.
- After switching, run `nsd-checkconf` and compare the SOA of every zone. If they do not match, restore the backed-up configuration.
- Even when you keep existing `zone:` definitions, check that `notify` and `provide-xfr` remain.

> [!NOTE]
> If a legacy script copied every file in the zone directory to NSD, reverse zones that dropped out of the inventory may still be served with stale content. When a candidate removes PTR records, check whether those hosts moved to another address in the inventory before deciding to keep them as static records or delete them.

### Updates

1. Before applying, compare the current generation with the candidate. Added and removed lines and old and new serials are shown per zone as JSON. A serial-only change is shown as `serial_only`. The comparison changes no files and no NSD state.

   ```sh
   certpouch dns diff --candidate PATH --zone-dir PATH
   ```

2. Apply.

   ```sh
   certpouch dns apply \
     --candidate /var/lib/certpouch/dns-staging/certpouch-zones-67890 \
     --zone-dir /var/lib/certpouch/nsd-zones \
     --nsd-config /etc/nsd/nsd.conf \
     --dns-address 127.0.0.1:53
   ```

What activation does:

- Revalidates every candidate and compares the serial NSD serves now with the contents of the management directory.
- Requests a reload only for the changed zones.
- Queries the SOA directly from the local NSD over TCP and succeeds when the expected serial comes back.
- Set `--dns-address` to the loopback address and port of the target NSD, bypassing any resolver. If a resolver runs on port 53 of the same host, use the authoritative NSD's port. See [NSD's control command](https://nsd.docs.nlnetlabs.nl/en/latest/manpages/nsd-control.html).

### Limiting removals

With `dns apply --max-removed-records N`, a candidate is refused if more than `N` record lines are removed or replaced across the existing zones.

- `0` refuses every candidate that removes or replaces any record.
- An update that changes the target of the same name counts as one replacement of the old record.
- Changes to the SOA and the zone-wide TTL are not counted.
- The check runs after the apply lock is taken and before NSD is queried or the candidate is applied.
- The default `-1` disables the limit.

### Failure and recovery

- If activation fails, the old records are reapplied with a serial newer than the candidate's.
- The file pointer switches at once, but NSD applies the zones one by one.
- If `.dns-apply-lock/recovery` is left after an abnormal exit or a failed rollback, the next run recovers by comparing the recorded generations with NSD's SOA serials.
- If zone registration at startup is interrupted, the synchronization that uses the dedicated include reads `.dns-apply-lock/startup-recovery` and reapplies the old zone configuration.
- If a generation or serial not in the record is found, it keeps the record and stops.

### Switching from an older version

- Stop synchronization and DNS activation by the old version before switching.
- The new binary's locks are released when the process exits.
- Do not remove `.dns-apply-guard` while running.
