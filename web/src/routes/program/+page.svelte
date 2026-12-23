<script lang="ts">
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
</script>

<section class="mwap-card stack">
  <div class="row" style="justify-content:space-between;">
    <h1 style="margin:0;">Program</h1>
    <span class="pill">{scopeStore.scope.label}</span>
  </div>
  <p class="muted" style="margin:0;">
    Reverse-chronological Client Goals &amp; Trainer Plan thread with recurring schedule rules (Issue #4) will mount here.
  </p>
  <div class="row">
    <a href="/programs" class="mwap-btn">Open Current Programs View</a>
  </div>
</section>
