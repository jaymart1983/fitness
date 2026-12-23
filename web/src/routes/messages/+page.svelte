<script lang="ts">
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
</script>

<section class="mwap-card stack">
  <div class="row" style="justify-content:space-between;">
    <h1 style="margin:0;">Messages</h1>
    <span class="pill">{scopeStore.scope.label}</span>
  </div>
  <p class="muted" style="margin:0;">
    Thread-based omnichannel Email, SMS, and Chat messaging (Issue #3) will mount here.
  </p>
  <div class="row">
    <a href="/chat" class="mwap-btn">Open Legacy Chat &amp; Form Checks</a>
    <a href="/reminders" class="mwap-btn">Open Scheduled Reminders</a>
  </div>
</section>
