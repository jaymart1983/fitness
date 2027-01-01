<script lang="ts">
  import AiThreadPanel from '$lib/mwap/components/AiThreadPanel.svelte';
</script>

<div class="stack assistant-page">
  <section class="mwap-card row" style="justify-content:space-between;">
    <h1 style="margin:0;">AI Coaching Assistant</h1>
  </section>

  <AiThreadPanel placeholder="Ask about workouts, form cues, equipment swaps, or client messages..." />
</div>

<style>
  .assistant-page {
    min-width: 0;
    max-width: 100%;
  }
</style>
