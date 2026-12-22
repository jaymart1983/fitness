<script lang="ts">
  let mcpUrl = $state('');
  $effect(() => {
    fetch('/api/settings/mcp', { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.json() : null))
      .then((d) => {
        if (d?.mcp_url) mcpUrl = d.mcp_url;
      });
  });
</script>

<main>
  <h1>Settings</h1>
  <p>MCP Endpoint: <code>{mcpUrl || 'Sign in to view MCP connection settings'}</code></p>
</main>
