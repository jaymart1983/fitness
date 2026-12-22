<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  let { children }: { children: Snippet } = $props();
</script>

<div style="max-width:1100px;margin:0 auto;padding:16px;">
  <header style="display:flex;justify-content:space-between;align-items:center;margin-bottom:20px;">
    <strong>Fitness</strong>
    <nav style="display:flex;gap:14px;">
      <a href="/">Home</a>
      <a href="/assistant">Assistant</a>
      <a href="/settings">Settings</a>
    </nav>
  </header>
  {@render children()}
</div>
