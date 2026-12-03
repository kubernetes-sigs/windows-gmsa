# Webhook Client Authentication

This draft adds optional mutual TLS (mTLS): the webhook verifies a caller's
client certificate before allowing HTTP requests. It does not change credential
specification processing or the admission response format.

## Enable Client Authentication

Start a rebuilt webhook image with `--client-ca-file=/client-ca/ca.crt`, pointing
to a PEM bundle of trusted client CA certificates. The webhook requires and
verifies client certificates on the entire HTTPS listener, including `/mutate`,
`/validate`, `/info`, and `/health`. Missing, expired, untrusted, and server-only
certificates are rejected at the TLS handshake. An unreadable, empty, or unusable
bundle stops startup; client authentication cannot be used with plaintext HTTP.

The `--cert-reload` server-certificate path preserves client authentication.
The client CA bundle is loaded at startup, not hot-reloaded. Restart the webhook
after changing that bundle. Use an overlapping old/new CA bundle during planned
rotation, then remove the old CA and restart after clients have migrated.

For the Helm chart, set `certificates.clientCASecretName` to an existing Secret
in the release namespace containing `ca.crt`. Only the public client CA bundle
belongs in this Secret; do not place client private keys in the webhook pod.
Select an image built from this branch: the chart's unchanged default released
image does not contain the new flag.

```yaml
certificates:
  clientCASecretName: webhook-client-ca
image:
  repository: <approved-registry>/<rebuilt-webhook-image>
  tag: <reviewed-build-tag>
```

When the client CA Secret is configured, the chart uses a TCP readiness probe.
Kubelet HTTPS probes do not present a client certificate. A TCP probe checks
listener availability only, not certificate validity, Kubernetes API access, or
successful admission. Monitor actual API-server webhook calls separately.
Non-chart deployments must update their probes before enabling mTLS.

## Configure the API Server

Use a dedicated client CA with tightly restricted certificate issuance. Do not
trust a general-purpose cluster CA that also issues certificates to ordinary
users. This implementation accepts any valid client certificate issued by the
configured CA; it does not authorize a certificate subject or infer API-server
identity from a certificate's common name.

Provision a client certificate with the client-authentication extended key usage
and its private key to the API server, not to the webhook or regular workloads.
Configure both admission controllers to use a credential kubeconfig via their
`kubeConfigFile` entries in an `AdmissionConfiguration`. Match the kubeconfig user
name to the webhook Service DNS name and port as Kubernetes specifies. Keep the
client private key in protected control-plane storage and out of source control.

The webhook configurations' `caBundle` verifies the webhook's **server**
certificate. It does not supply or configure the API server's client certificate.
See Kubernetes' [Authenticate API servers documentation](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#authenticate-api-servers).

Managed control planes may not expose these settings. Confirm support with the
owning service team; this branch does not configure AKS control-plane credentials
or claim a production deployment has been protected.

## Compatibility and Rollout

The empty flag/chart default preserves existing unauthenticated-client behavior
and logs a startup warning. Merely deploying this code without enabling the
client CA does **not** protect against direct webhook callers. Existing server
certificate validation and Kubernetes admission authorization remain necessary.

Before enabling mTLS, configure all API-server replicas with the dedicated client
certificate and verify both mutating and validating calls in an isolated cluster.
Build and scan the new image, update non-chart probes, canary the deployment, and
monitor admission errors and latency. With `failurePolicy: Fail`, an incompatible
client certificate can block matching API requests. Retain a reviewed rollback
plan; disabling client authentication restores the original direct-call exposure.
This draft changes neither webhook failure policies nor the released image tag.

## Validation

From the `admission-webhook` directory:

```shell
go test -mod=vendor -count=1 -run 'TestClientAuthTLSConfig|TestWebhookClientAuthentication' .
go test -mod=vendor -count=1 .
```

The TLS tests use temporary locally generated test certificates. They cover both
server-certificate reload modes, verified clients, clients without certificates,
untrusted issuers, expired certificates, wrong extended key usage, and startup
refusal for invalid CA configuration or plaintext HTTP. Existing unit tests cover
admission behavior. These local tests do not replace an API-server end-to-end
test, certificate-rotation test, image validation, or staged rollout.