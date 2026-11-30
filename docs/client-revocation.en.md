# Client revocation

[日本語](client-revocation.md)

This guide stops a specific client from fetching certificates without restarting the distribution server, for example after its credentials leak.

## Configure

1. In the distribution server's `server.yaml`, set `distribution.revocation_file` to the absolute path of the revocation list.

   ```yaml
   distribution:
     revocation_file: "/etc/certpouch/revocations.yaml"
     revocation_refresh: "5s"
   ```

2. Write a valid list at that path and make it readable by the distribution service user. To start with no entries, set both arrays below to `[]`.
3. Validate with `certpouch server --check-config --config PATH`, then restart the distribution server.

- The running server rereads the list every 5 seconds by default.
- Change the interval with `distribution.revocation_refresh`, to any duration of at least 1 second.

## Write the revocation list

As in the [revocation list example](../configs/revocations.example.yaml), write both arrays explicitly.

```yaml
client_ids: ["web-server-01"]
client_certificate_sha256: []
```

| Key | Value |
| --- | --- |
| `client_ids` | Client IDs to stop |
| `client_certificate_sha256` | SHA-256 of mTLS leaf certificates to stop, as 64 lowercase hex characters, the same notation as in [mTLS](mtls.en.md) |

To lift all revocations, set both arrays to empty explicitly.

## Updating the list

- Edit a separate file as an administrator, then rename it over the list on the same file system.
- Give the distribution server read permission only. Do not let the distribution server or other users edit it.
- If an incomplete file is loaded, distribution authentication stops until a valid list is loaded.
- Deleting the file also stops authentication.

## Effect and limits

- Once the server rereads the list, new retrieval requests from revoked clients get 401, even on an established connection.
- In inventory mode with `distribution.auth: ip`, requests without an ID can still qualify by source IP. To stop retrieval by a specific source in this mode, remove its inventory permission and confirm the server has reloaded it. See [IP-only inventory mode](distribution-clients.en.md#ip-only-inventory-mode).
- Downloads whose response has already started, and private keys a host fetched earlier, cannot be recalled.
- Replace the leaked token or certificate before lifting the revocation.
- Adding to or removing from the list never grants permissions beyond the existing client authentication and IP authorization.
