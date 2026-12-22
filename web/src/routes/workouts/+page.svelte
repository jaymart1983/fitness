<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';
  import VideoTimelineEditor, { type ExportResult } from '$lib/mwap/components/VideoTimelineEditor.svelte';

  interface Workout {
    id: string;
    title: string;
    description: string;
    category: string;
    difficulty: string;
    coaching_cues: string[];
    required_equipment: string[];
    video_asset_id?: string;
    thumbnail_asset_id?: string;
  }

  let workouts = $state<Workout[]>([]);
  let filterByClientEquip = $state(true);
  let clientEquipCount = $state(0);
  let showStudio = $state(false);

  let title = $state('');
  let description = $state('');
  let category = $state('Strength');
  let difficulty = $state('intermediate');
  let cuesText = $state('');
  let equipText = $state('');
  let videoAssetId = $state('');
  let thumbnailAssetId = $state('');
  let editProjectJson = $state<Record<string, unknown>>({});
  let saving = $state(false);
  let statusMsg = $state('');

  async function loadWorkouts(clientId: string, matchEquip: boolean) {
    const qs =
      clientId && matchEquip
        ? `?client_id=${encodeURIComponent(clientId)}&match_equipment=1`
        : '';
    const res = await apiFetch<{
      workouts: Workout[];
      filtered_by_client: boolean;
      equipment_count: number;
    }>(`/api/fitness/workouts${qs}`);
    workouts = res.workouts ?? [];
    clientEquipCount = res.equipment_count ?? 0;
  }

  async function uploadBlob(blob: Blob): Promise<string> {
    const resp = await fetch('/api/media/upload', {
      method: 'POST',
      credentials: 'include',
      body: blob
    });
    if (!resp.ok) throw new Error(`Upload failed (${resp.status})`);
    const data = (await resp.json()) as { id: string };
    return data.id;
  }

  async function handleStudioExport(res: ExportResult) {
    videoAssetId = await uploadBlob(res.videoBlob);
    if (res.thumbnailBlob) {
      thumbnailAssetId = await uploadBlob(res.thumbnailBlob);
    }
    editProjectJson = res.projectJson as unknown as Record<string, unknown>;
    statusMsg = 'Rendered video & thumbnail uploaded! Fill in workout details and click Save Workout.';
  }

  async function saveWorkout(e: SubmitEvent) {
    e.preventDefault();
    if (!title.trim() || saving) return;
    saving = true;
    try {
      await apiFetch('/api/fitness/workouts', {
        method: 'POST',
        body: JSON.stringify({
          title: title.trim(),
          description: description.trim(),
          category,
          difficulty,
          coaching_cues: cuesText
            .split('\n')
            .map((s) => s.trim())
            .filter(Boolean),
          required_equipment: equipText
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          video_asset_id: videoAssetId,
          thumbnail_asset_id: thumbnailAssetId,
          edit_project_json: editProjectJson
        })
      });
      title = '';
      description = '';
      cuesText = '';
      equipText = '';
      videoAssetId = '';
      thumbnailAssetId = '';
      editProjectJson = {};
      showStudio = false;
      statusMsg = 'Workout saved to library!';
      await loadWorkouts(workspace.selectedClientId ?? '', filterByClientEquip);
    } finally {
      saving = false;
    }
  }

  async function deleteWorkout(id: string) {
    await apiFetch(`/api/fitness/workouts/${encodeURIComponent(id)}`, { method: 'DELETE' });
    await loadWorkouts(workspace.selectedClientId ?? '', filterByClientEquip);
  }

  $effect(() => {
    const cid = workspace.isTrainer ? (workspace.selectedClientId ?? '') : '';
    void loadWorkouts(cid, filterByClientEquip);
  });
</script>

<div class="stack">
  <section class="mwap-card row" style="justify-content:space-between;">
    <div>
      <h1 style="margin:0;">
        {#if workspace.isTrainer && workspace.selectedClient}
          Workouts for {workspace.selectedClient.display_name}
        {:else}
          Workout Library &amp; Video Studio
        {/if}
      </h1>
      <p class="muted" style="margin:0.2rem 0 0;">
        {#if workspace.isTrainer && workspace.selectedClient && filterByClientEquip}
          Filtered to match {workspace.selectedClient.display_name}'s {clientEquipCount} available equipment item(s) + bodyweight exercises.
        {:else}
          Record multi-clip demos, stitch &amp; trim, add coaching text overlays + voiceover, and save to your reusable library.
        {/if}
      </p>
    </div>
    <div class="row">
      {#if workspace.isTrainer && workspace.selectedClient}
        <button
          type="button"
          class="mwap-btn"
          onclick={() => (filterByClientEquip = !filterByClientEquip)}
        >
          {filterByClientEquip ? 'Show All Library Workouts' : 'Filter by Client Equipment'}
        </button>
      {/if}
      {#if workspace.isTrainer}
        <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => (showStudio = !showStudio)}>
          {showStudio ? 'Close Studio' : '+ Create / Record Workout'}
        </button>
      {/if}
    </div>
  </section>

  {#if statusMsg}
    <p class="muted">{statusMsg}</p>
  {/if}

  {#if showStudio && workspace.isTrainer}
    <VideoTimelineEditor onExport={handleStudioExport} />

    <form class="mwap-card stack" onsubmit={saveWorkout}>
      <h2 style="margin:0;">Workout Details</h2>
      <div class="grid-2">
        <label class="stack">
          <span>Workout Title</span>
          <input class="mwap-input" required placeholder="e.g. Bulgarian Split Squat" bind:value={title} />
        </label>
        <label class="stack">
          <span>Category</span>
          <input class="mwap-input" placeholder="Lower Body, Upper Push, Mobility…" bind:value={category} />
        </label>
        <label class="stack">
          <span>Difficulty</span>
          <select class="mwap-input" bind:value={difficulty}>
            <option value="beginner">Beginner</option>
            <option value="intermediate">Intermediate</option>
            <option value="advanced">Advanced</option>
          </select>
        </label>
        <label class="stack">
          <span>Required Equipment (comma-separated, leave blank for bodyweight)</span>
          <input class="mwap-input" placeholder="Dumbbells, Bench" bind:value={equipText} />
        </label>
      </div>
      <label class="stack">
        <span>Description</span>
        <textarea class="mwap-input" rows="2" bind:value={description}></textarea>
      </label>
      <label class="stack">
        <span>Coaching Cues (one per line — also used by AI Form Evaluation)</span>
        <textarea class="mwap-input" rows="3" placeholder="Keep chest tall&#10;Control 3-second lowering phase" bind:value={cuesText}></textarea>
      </label>
      <div class="row">
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={saving}>
          {saving ? 'Saving…' : 'Save to Workout Library'}
        </button>
        {#if videoAssetId}
          <span class="pill">Video attached</span>
        {/if}
      </div>
    </form>
  {/if}

  {#if workouts.length === 0}
    <section class="mwap-card">
      <p class="muted" style="margin:0;">
        No workouts match this client's current equipment yet. Add equipment in <a href="/equipment">Equipment</a> or click "Show All Library Workouts".
      </p>
    </section>
  {:else}
    <section class="grid-2">
      {#each workouts as wkt (wkt.id)}
        <article class="mwap-card stack">
          <div class="row" style="justify-content:space-between;">
            <strong>{wkt.title}</strong>
            <span class="pill">{wkt.category} · {wkt.difficulty}</span>
          </div>
          {#if wkt.video_asset_id}
            <video
              src="/api/media/{encodeURIComponent(wkt.video_asset_id)}"
              poster={wkt.thumbnail_asset_id ? `/api/media/${encodeURIComponent(wkt.thumbnail_asset_id)}` : undefined}
              controls
              playsinline
              class="wkt-video"
            >
              <track kind="captions" />
            </video>
          {/if}
          {#if wkt.description}
            <p class="muted" style="margin:0;">{wkt.description}</p>
          {/if}
          {#if wkt.coaching_cues && wkt.coaching_cues.length > 0}
            <ul class="cues-list">
              {#each wkt.coaching_cues as cue, idx (idx)}
                <li>{cue}</li>
              {/each}
            </ul>
          {/if}
          <div class="row" style="justify-content:space-between;">
            <div class="row">
              {#if (wkt.required_equipment ?? []).length === 0}
                <span class="pill">Bodyweight</span>
              {:else}
                {#each wkt.required_equipment ?? [] as eq (eq)}
                  <span class="pill">{eq}</span>
                {/each}
              {/if}
            </div>
            {#if workspace.isTrainer}
              <button type="button" class="mwap-btn" onclick={() => deleteWorkout(wkt.id)}>Delete</button>
            {/if}
          </div>
        </article>
      {/each}
    </section>
  {/if}
</div>

<style>
  .wkt-video {
    width: 100%;
    border-radius: var(--r-md);
    background: #0d1117;
    max-height: 240px;
  }
  .cues-list {
    margin: 0;
    padding-left: 1.2rem;
    font-size: 0.9rem;
  }
</style>
