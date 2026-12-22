<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';

  interface EquipmentItem {
    id: string;
    name: string;
    category: string;
    details: string;
    photo_asset_id?: string;
    detected_by_ai: boolean;
  }

  let items = $state<EquipmentItem[]>([]);
  let scanning = $state(false);
  let scanNotes = $state('');
  let statusMsg = $state('');

  let manualName = $state('');
  let manualCategory = $state('Free Weights');
  let manualDetails = $state('');

  async function loadEquipment() {
    const res = await apiFetch<{ equipment: EquipmentItem[] }>('/api/fitness/equipment');
    items = res.equipment ?? [];
  }

  async function scanGymMedia(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const files = input.files;
    if (!files || files.length === 0) return;

    scanning = true;
    statusMsg = `Uploading ${files.length} file(s) and parsing available equipment with AI…`;
    try {
      const assetIds: string[] = [];
      for (const file of Array.from(files)) {
        const resp = await fetch('/api/media/upload', {
          method: 'POST',
          credentials: 'include',
          body: file
        });
        if (!resp.ok) throw new Error(`Upload failed (${resp.status})`);
        const data = (await resp.json()) as { id: string };
        assetIds.push(data.id);
      }

      const scanRes = await apiFetch<{ detected: EquipmentItem[] }>('/api/fitness/equipment/scan', {
        method: 'POST',
        body: JSON.stringify({ media_asset_ids: assetIds, notes: scanNotes.trim() })
      });
      statusMsg = `AI detected ${scanRes.detected?.length ?? 0} piece(s) of equipment!`;
      scanNotes = '';
      await loadEquipment();
    } catch (err) {
      statusMsg = err instanceof Error ? err.message : 'Scan failed';
    } finally {
      scanning = false;
      input.value = '';
    }
  }

  async function addManual(e: SubmitEvent) {
    e.preventDefault();
    if (!manualName.trim()) return;
    await apiFetch('/api/fitness/equipment', {
      method: 'POST',
      body: JSON.stringify({
        name: manualName.trim(),
        category: manualCategory,
        details: manualDetails.trim()
      })
    });
    manualName = '';
    manualDetails = '';
    await loadEquipment();
  }

  async function removeItem(id: string) {
    await apiFetch(`/api/fitness/equipment/${encodeURIComponent(id)}`, { method: 'DELETE' });
    await loadEquipment();
  }

  $effect(() => {
    void loadEquipment();
  });
</script>

<div class="stack">
  <section class="mwap-card stack">
    <h1 style="margin:0;">Client Facility &amp; Equipment Profile</h1>
    <p class="muted" style="margin:0;">
      No typing needed: snap photos or record a quick 30-second walkthrough video of your gym or home setup.
      AI automatically parses every machine, weight range, and accessory for your trainer.
    </p>
    <div class="row">
      <input
        class="mwap-input"
        style="flex:1;min-width:220px;"
        placeholder="Optional note (e.g. Home garage gym or Planet Fitness)"
        bind:value={scanNotes}
      />
      <label class="mwap-btn mwap-btn-primary" style="cursor:pointer;">
        {scanning ? 'Scanning with AI…' : 'Upload / Capture Gym Photos or Video'}
        <input type="file" accept="image/*,video/*" capture="environment" multiple onchange={scanGymMedia} hidden disabled={scanning} />
      </label>
    </div>
    {#if statusMsg}
      <p class="muted" style="margin:0;">{statusMsg}</p>
    {/if}
  </section>

  <section class="mwap-card stack">
    <h2 style="margin:0;">Available Equipment ({items.length})</h2>
    {#if items.length === 0}
      <p class="muted">No equipment listed yet. Upload a gym photo/video above to populate automatically.</p>
    {:else}
      <div class="grid-2">
        {#each items as item (item.id)}
          <div class="equip-card">
            <div>
              <div class="row">
                <strong>{item.name}</strong>
                <span class="pill">{item.category}</span>
                {#if item.detected_by_ai}
                  <span class="pill">AI Parsed</span>
                {/if}
              </div>
              {#if item.details}
                <p class="muted" style="margin:0.25rem 0 0;">{item.details}</p>
              {/if}
            </div>
            <button type="button" class="mwap-btn" onclick={() => removeItem(item.id)}>Remove</button>
          </div>
        {/each}
      </div>
    {/if}
  </section>

  <form class="mwap-card row" onsubmit={addManual}>
    <input class="mwap-input" placeholder="Quick-add item (optional)" bind:value={manualName} />
    <input class="mwap-input" placeholder="Category" bind:value={manualCategory} />
    <input class="mwap-input" style="flex:1;" placeholder="Details (e.g. 5–50 lb)" bind:value={manualDetails} />
    <button type="submit" class="mwap-btn">Add Item</button>
  </form>
</div>

<style>
  .equip-card {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
  }
</style>
