<script lang="ts">
  import ConnectGmailCard from '$lib/mwap/components/ConnectGmailCard.svelte';

  let mcpUrl = $state('');

  $effect(() => {
    fetch('/api/settings/mcp', { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.json() : null))
      .then((d) => {
        if (d?.mcp_url) mcpUrl = d.mcp_url;
      });
  });
</script>

<div class="stack">
  <section class="mwap-card">
    <h1 style="margin:0;">Settings</h1>
    <p class="muted" style="margin:0.25rem 0 0;">
      Connect your personal or work Gmail account for coaching emails, or manage MCP AI clients.
    </p>
  </section>

  <ConnectGmailCard nextPath="/settings" />

  <section class="mwap-card stack">
    <h2 style="margin:0;">Connected AI &amp; MCP</h2>
    <p class="muted" style="margin:0;">
      MCP Endpoint: <code>{mcpUrl || 'Sign in to view MCP connection settings'}</code>
    </p>
  </section>
</div>
