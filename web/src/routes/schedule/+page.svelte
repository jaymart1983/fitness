<script lang="ts">
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
</script>

<section class="mwap-card stack">
  <div class="row" style="justify-content:space-between;">
    <h1 style="margin:0;">Schedule</h1>
    <span class="pill">{scopeStore.scope.label}</span>
  </div>
  <p class="muted" style="margin:0;">
    Calendar &amp; list schedule view, GPS gym check-in, and Active Workout PWA mode (Issue #5) will mount here.
  </p>
  <div class="row">
    <a href="/programs" class="mwap-btn">Open Current Schedule View</a>
  </div>
</section>
