# Expeditor Setup Guides for Third-Party Service Integrations

## All Services

Make Expeditor's webhook reachable over HTTPS: set up [HTTP tunneling](./http-tunnel.md), or configure a [TLS server certificate](../config/webhook.md#tls).

## Slack

- Create, install, and configure a Slack app:

  - **Using [OAuth tokens](./slack/oauth.md):**  
    ✅ More secure: no long-lived token in the environment, and token rotation once `expo` supports it (planned).  
    ❌ Requires a one-time interactive authorization.

  - **Using a static [bot token](./slack/token.md):**  
    ✅ Simpler: no OAuth authorization flow.  
    ❌ A long-lived token in the environment: easier to compromise, harder to replace.

- Review the [permissions](./slack/permissions.md) that the Slack app requires.
