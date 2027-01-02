# Expeditor Setup - Slack OAuth

> [!NOTE]
> Steps 1 and 2 are the same in the static [bot token](./token.md) mode.

## Step 1: Create a Slack App

<https://api.slack.com/apps?new_app=1> > From scratch > Paste a manifest > YAML:

```yaml
display_information:
  name: Expeditor
  description: Code review expeditor
  background_color: "#8250DF"
features:
  app_home:
    home_tab_enabled: false
    messages_tab_enabled: true
    messages_tab_read_only_enabled: false
  bot_user:
    display_name: Expeditor
    always_online: true
  slash_commands:
    - command: /expo
      description: Expeditor command
      should_escape: true
      usage_hint: "[help]"
oauth_config:
  scopes:
    bot:
      - app_mentions:read
      - bookmarks:read
      - bookmarks:write
      - canvases:read
      - canvases:write
      - channels:history
      - channels:manage
      - channels:read
      - channels:write.invites
      - channels:write.topic
      - chat:write
      - chat:write.customize
      - code_channels:manage
      - commands
      - dnd:read
      - files:read
      - files:write
      - groups:history
      - groups:read
      - groups:write
      - groups:write.invites
      - groups:write.topic
      - im:history
      - im:write
      - metadata.message:read
      - mpim:read
      - reactions:read
      - reactions:write
      - usergroups:read
      - users.profile:read
      - users:read
      - users:read.email
    bot_optional:
      - canvases:read
      - canvases:write
      - code_channels:manage
      - metadata.message:read
      - mpim:read
  pkce_enabled: false
settings:
  event_subscriptions:
    bot_events:
      - app_mention
      - channel_archive
      - channel_unarchive
      - dnd_updated_user
      - group_archive
      - group_unarchive
      - member_joined_channel
      - member_left_channel
      - message.channels
      - message.groups
      - message.im
      - reaction_added
      - reaction_removed
  interactivity:
    is_enabled: true
  org_deploy_enabled: true
  socket_mode_enabled: true
  is_mcp_enabled: false
  token_rotation_enabled: false
  app_level_token_rotation_enabled: false
```

## Step 2: Install the App

Left Sidebar > Settings > Install App:

- Click the "Install to Workspace" button
- Click the "Allow" button

## Step 3: Expeditor Configuration

Left Sidebar > Settings > Basic Information:

- Client ID
- Client Secret _(click the "Show" button)_
- Signing Secret _(click the "Show" button)_

Set these environment variables, based on the Slack app details above:

- `EXPO_SLACK_CLIENT_ID`
- `EXPO_SLACK_CLIENT_SECRET`
- `EXPO_SLACK_SIGNING_SECRET`

Choose one of these two options:

- [Set up HTTP tunneling for the webhook](../http-tunnel.md), or
- [Configure the webhook to use a TLS server certificate](../../config/webhook.md#tls)

## Step 4: Slack App Settings

Left Sidebar > Settings > Socket Mode:

- Enable Socket Mode: Yes → No
- Click the "Disable" button

Left Sidebar > Features > Interactivity & Shortcuts:

- Interactivity: No → Yes
- Request URL: `https://YOUR.SERVER.ADDRESS/webhook/slack`
- Click the "Save Changes" button

Left Sidebar > Features > Slash Commands:

- Click the pencil ("Edit") button
- Request URL: `https://YOUR.SERVER.ADDRESS/webhook/slack`
- Click the "Save" button

Left Sidebar > Features > OAuth & Permissions:

- Redirect URLs:
  - Click the "Add New Redirect URL" button
  - Enter the URL `https://YOUR.SERVER.ADDRESS/oauth/slack`, and click the "Add" button
  - Click the "Save URLs" button

> [!NOTE]
> The last step below - setting the request URL of the Slack app's event subscriptions - requires `expo` to be properly configured (according to [step 3](#step-3-expeditor-configuration) and the OAuth redirect URL above) and running, to demonstrate to Slack that you can receive and respond correctly to a [`url_verification`](https://docs.slack.dev/reference/events/url_verification/) test event.

(Re)start `expo` for the new settings to take effect, and to retrieve an OAuth access token.

Left Sidebar > Features > Event Subscriptions:

- Request URL: `https://YOUR.SERVER.ADDRESS/webhook/slack`
- Click the "Save Changes" button
