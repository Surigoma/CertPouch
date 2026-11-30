# Mutual TLS for the distribution API

[日本語](mtls.md)

With mutual TLS (mTLS) enabled, the distribution server verifies a client certificate when the HTTPS connection is established.

- The API compares the SHA-256 fingerprint of the verified leaf certificate with the client ID's configuration.
- With the default `auth: token`, token authentication still applies. To use mTLS alone, set `distribution.auth: mtls` or `distribution.clients[].auth: mtls` and omit the corresponding `token_hash_file`. Both modes apply the retrieval rules configured for the client. For a comparison of modes and the client keys, see [distribution clients and authentication](distribution-clients.en.md).

## Server configuration

1. Set `distribution.tls.client_ca` to the absolute path of the CA bundle that verifies client certificates. If possible, use a client CA separate from the one for the distributed server certificates.
2. Add `client_certificate_sha256` to each enabled client.

```yaml
distribution:
  tls:
    certificate_file: "/etc/certpouch/tls/server.crt"
    private_key_file: "/etc/certpouch/tls/server.key"
    client_ca: "/etc/certpouch/tls/client-ca.pem"
  clients:
    - id: "web-server-01"
      enabled: true
      token_hash_file: "/etc/certpouch/credentials/web-server-01.sha256"
      client_certificate_sha256:
        - "<SHA-256 of the leaf certificate as 64 lowercase hex characters>"
```

Add this excerpt to your existing `server.yaml`. Also configure the HTTPS listener, the publication store, the certificate verification settings, and the source rules. See the [server configuration specification](SPEC/02-configuration.en.md).

Compute the fingerprint over the leaf certificate in DER form.

```sh
openssl x509 -in client.crt -outform DER | openssl dgst -sha256
```

### Certificate rotation

Enabled clients cannot share a fingerprint.

1. Register both the old and new fingerprints for the same client ID and restart.
2. Deliver the new certificate to the client and check that it works.
3. Remove the old fingerprint and restart.

To reject a leaked certificate without a restart, configure [client revocation](client-revocation.en.md).

## Client configuration

```yaml
client:
  tls_certificate: "/etc/certpouch/client.crt"
  tls_private_key: "/etc/certpouch/client.key"
```

- Set both `client.tls_certificate` and `client.tls_private_key` to the absolute paths of the client's PEM certificate and private key.
- For a client whose server side uses `auth: mtls`, set `client.auth: mtls` and omit `client.token_file`.
- Issue the client certificate for Client Authentication.
- With intermediates, append them after the leaf.
- Keep the private key at 0600, as the default protection requires.
- `server.ca_file`, which verifies the distribution server's certificate, is still required.

## Before enabling it

- While mTLS is enabled, every HTTPS connection, including health checks, needs a trusted client certificate.
- A certificate not bound to an API ID gets 401 on distribution operations.
- If existing monitoring has no client certificate, give it one before you switch.
- TLS verification of the deployed service (`verify_tls`) and mTLS to the distribution API are separate connections.
