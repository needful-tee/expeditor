# Expeditor Setup - HTTP Tunneling

Third-party services that send event notifications to Expeditor's webhook expect it to have a publicly reachable network address that accepts HTTPS requests.

If you have a DNS record pointing to your server, and a corresponding TLS server certificate signed by a publicly trusted Certificate Authority (CA), you can [configure the webhook to use this TLS certificate](../config/webhook.md#tls) in order to receive HTTPS requests directly.

Otherwise, you need a [reverse proxy that terminates TLS](https://en.wikipedia.org/wiki/TLS_termination_proxy) in front of `expo`, such as [ngrok](https://ngrok.com/docs/share-localhost/quickstart), [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/), a load balancer, etc.
