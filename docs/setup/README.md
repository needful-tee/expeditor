# Expeditor Setup Guides for Third-Party Service Integrations

## All Services

Make Expeditor's webhook reachable over HTTPS: set up [HTTP tunneling](./http-tunnel.md), or configure a [TLS server certificate](../config/webhook.md#tls).

## Slack

- Create, install, and configure a Slack app:

  - **Using [OAuth tokens](./slack/oauth.md):**  
    ✅ Much more secure.  
    ❌ Requires a one-time interactive authorization.

  - **Using a static [bot token](./slack/token.md):**  
    ✅ No need for any OAuth authorization or refresh flow.  
    ❌ Easier to compromise, harder to rotate.

- Review the [permissions](./slack/permissions.md) that the Slack app requires.
