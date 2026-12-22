<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';

  interface EquipmentItem {
    id: string;
    client_id: string;
    name: string;
    category: string;
    details: string;
    photo_asset_id?: string;
    detected_by_ai: boolean;
  }

  let items = $state<EquipmentItem[]>([]);
  let targetClientId = $state('');
  let scanning = $state(false);
  let scanNotes = $state('');
  let statusMsg = $state('');

  let manualName = $state('');
  let manualCategory = $state('Free Weights');
  let manualDetails = $state('');

  function clientNameFor(cid: string): string {
    return workspace.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
  }

  async function loadEquipment(clientId: string) {
    const qs = clientId ? `?client_id=${encodeURIComponent(clientId)}` : '';
    const res = await apiFetch<{ equipment: EquipmentItem[] }>(`/api/fitness/equipment${qs}`);
    items = res.equipment ?? [];
  }

  async function scanGymMedia(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const files = input.files;
    if (!files || files.length === 0) return;

    const cid = workspace.isTrainer ? (workspace.selectedClientId || targetClientId) : workspace.me?.user_id || '';
    if (!cid) {
      statusMsg = 'Select a client first to attach scanned equipment.';
      input.value = '';
      return;
    }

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
        body: JSON.stringify({ client_id: cid, media_asset_ids: assetIds, notes: scanNotes.trim() })
      });
      statusMsg = `AI detected ${scanRes.detected?.length ?? 0} piece(s) of equipment!`;
      scanNotes = '';
      await loadEquipment(workspace.effectiveClientId);
      await workspace.refresh();
    } catch (err) {
      statusMsg = err instanceof Error ? err.message : 'Scan failed';
    } finally {
      scanning = false;
      input.value = '';
    }
  }

  async function addManual(e: SubmitEvent) {
    e.preventDefault();
    const cid = workspace.isTrainer ? (workspace.selectedClientId || targetClientId) : workspace.me?.user_id || '';
    if (!manualName.trim() || !cid) return;
    await apiFetch('/api/fitness/equipment', {
      method: 'POST',
      body: JSON.stringify({
        client_id: cid,
        name: manualName.trim(),
        category: manualCategory,
        details: manualDetails.trim()
      })
    });
    manualName = '';
    manualDetails = '';
    await loadEquipment(workspace.effectiveClientId);
    await workspace.refresh();
  }

  async function removeItem(id: string) {
    await apiFetch(`/api/fitness/equipment/${encodeURIComponent(id)}`, { method: 'DELETE' });
    await loadEquipment(workspace.effectiveClientId);
    await workspace.refresh();
  }

  $effect(() => {
    const cid = workspace.effectiveClientId;
    if (!targetClientId && workspace.myClients.length > 0) {
      targetClientId = workspace.myClients[0].user_id;
    }
    if (workspace.authenticated) {
      void loadEquipment(cid);
    }
  });
</script>

<div class="stack">
  <section class="mwap-card stack">
    <h1 style="margin:0;">
      {#if workspace.isTrainer && workspace.selectedClient}
        {workspace.selectedClient.display_name}'s Available Equipment
      {:else if workspace.isTrainer}
        All Clients' Equipment Profiles
      {:else}
        My Gym &amp; Home Equipment
      {/if}
    </h1>
    <p class="muted" style="margin:0;">
      No typing needed: snap photos or record a quick walkthrough video of the gym/home setup.
      AI parses every machine and weight range automatically, and Workouts filter to match!
    </p>
    <div class="row">
      {#if workspace.isTrainer && !workspace.selectedClient}
        <select class="mwap-input" bind:value={targetClientId}>
          {#each workspace.myClients as cli (cli.user_id)}
            <option value={cli.user_id}>{cli.display_name}</option>
          {/each}
        </select>
      {/if}
      <input
        class="mwap-input"
        style="flex:1;min-width:200px;"
        placeholder="Optional note (e.g. Home garage gym)"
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
                {#if workspace.isTrainer && !workspace.selectedClient}
                  <span class="pill">{clientNameFor(item.client_id)}</span>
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
