<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
  import VideoTimelineEditor, { type ExportResult } from '$lib/mwap/components/VideoTimelineEditor.svelte';

  interface SessionWorkoutLog {
    id: string;
    session_id: string;
    client_id: string;
    workout_id: string;
    workout_title: string;
    recorded_sets: number;
    recorded_reps: number;
    recorded_weight: number;
    unit: string;
    completed: boolean;
    notes?: string;
    recorded_at: string;
  }

  interface WorkoutView {
    id: string;
    trainer_id: string;
    title: string;
    description: string;
    category: string;
    difficulty: string;
    visibility: 'global' | 'private';
    is_global: boolean;
    author_name: string;
    author_active: boolean;
    default_sets: number;
    default_reps: number;
    default_weight: number;
    weight_unit: string;
    coaching_cues: string[];
    required_equipment: string[];
    equipment_catalog_ids?: string[];
    video_asset_id?: string;
    thumbnail_asset_id?: string;
    photo_asset_ids?: string[];
    audio_asset_id?: string;
    assign_all_clients: boolean;
    assigned_client_ids?: string[];
    assigned_group_ids?: string[];
    edit_project_json?: Record<string, unknown>;
    can_edit: boolean;
    can_delete: boolean;
    prior_logs?: SessionWorkoutLog[];
    latest_log?: SessionWorkoutLog | null;
    created_at: string;
  }

  interface EquipmentOption {
    id: string;
    name: string;
    category: string;
    scope: string;
  }

  type CatalogTab = 'all' | 'global' | 'private';

  let workouts = $state<WorkoutView[]>([]);
  let equipmentCatalog = $state<EquipmentOption[]>([]);
  let catalogTab = $state<CatalogTab>('all');
  let searchQuery = $state('');
  let filterByClientEquip = $state(false);
  let assignedOnly = $state(false);
  let clientEquipCount = $state(0);
  let loading = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');

  // Studio / Form state (Trainer only)
  let showStudio = $state(false);
  let editingId = $state<string | null>(null);
  let editingLockedGlobal = $state(false);

  let title = $state('');
  let description = $state('');
  let category = $state('Strength');
  let difficulty = $state('intermediate');
  let isGlobal = $state(false);
  let defaultSets = $state(3);
  let defaultReps = $state(10);
  let defaultWeight = $state(0);
  let weightUnit = $state<'lb' | 'kg'>('lb');
  let cuesText = $state('');
  let selectedEquipmentIds = $state<string[]>([]);
  let customEquipmentText = $state('');
  let videoAssetId = $state('');
  let thumbnailAssetId = $state('');
  let photoAssetIds = $state<string[]>([]);
  let audioAssetId = $state('');
  let editProjectJson = $state<Record<string, unknown>>({});

  // Client Visibility Picker state
  let assignAllClients = $state(true);
  let assignedClientIds = $state<string[]>([]);
  let assignedGroupIds = $state<string[]>([]);

  let saving = $state(false);
  let uploadingPhotos = $state(false);
  let uploadingAudio = $state(false);

  // Client expandable prior logs state
  let expandedLogs = $state<Record<string, boolean>>({});

  let allGroups = $derived([...scopeStore.manualGroups, ...scopeStore.autoGymGroups]);

  function resetForm() {
    editingId = null;
    editingLockedGlobal = false;
    title = '';
    description = '';
    category = 'Strength';
    difficulty = 'intermediate';
    isGlobal = false;
    defaultSets = 3;
    defaultReps = 10;
    defaultWeight = 0;
    weightUnit = 'lb';
    cuesText = '';
    selectedEquipmentIds = [];
    customEquipmentText = '';
    videoAssetId = '';
    thumbnailAssetId = '';
    photoAssetIds = [];
    audioAssetId = '';
    editProjectJson = {};
    assignAllClients = true;
    assignedClientIds = [];
    assignedGroupIds = [];
  }

  function startNewWorkout() {
    resetForm();
    if (scopeStore.selectedClientId) {
      assignAllClients = false;
      assignedClientIds = [scopeStore.selectedClientId];
    } else if (scopeStore.selectedGroup) {
      assignAllClients = false;
      assignedGroupIds = [scopeStore.selectedGroup.id];
    }
    showStudio = true;
    statusMsg = '';
    errorMsg = '';
  }

  function startEditWorkout(wkt: WorkoutView) {
    editingId = wkt.id;
    editingLockedGlobal = wkt.is_global;
    title = wkt.title;
    description = wkt.description ?? '';
    category = wkt.category || 'Strength';
    difficulty = wkt.difficulty || 'intermediate';
    isGlobal = wkt.is_global;
    defaultSets = wkt.default_sets ?? 3;
    defaultReps = wkt.default_reps ?? 10;
    defaultWeight = wkt.default_weight ?? 0;
    weightUnit = wkt.weight_unit === 'kg' ? 'kg' : 'lb';
    cuesText = (wkt.coaching_cues ?? []).join('\n');

    const matchedIds = new Set(wkt.equipment_catalog_ids ?? []);
    selectedEquipmentIds = [...matchedIds];
    const matchedNames = new Set(
      equipmentCatalog.filter((e) => matchedIds.has(e.id)).map((e) => e.name.toLowerCase())
    );
    const extras = (wkt.required_equipment ?? []).filter((name) => !matchedNames.has(name.toLowerCase()));
    customEquipmentText = extras.join(', ');

    videoAssetId = wkt.video_asset_id ?? '';
    thumbnailAssetId = wkt.thumbnail_asset_id ?? '';
    photoAssetIds = [...(wkt.photo_asset_ids ?? [])];
    audioAssetId = wkt.audio_asset_id ?? '';
    editProjectJson = wkt.edit_project_json ?? {};
    assignAllClients = wkt.assign_all_clients;
    assignedClientIds = [...(wkt.assigned_client_ids ?? [])];
    assignedGroupIds = [...(wkt.assigned_group_ids ?? [])];
    showStudio = true;
    statusMsg = '';
    errorMsg = '';
  }

  async function loadWorkouts() {
    if (!scopeStore.authenticated) return;
    loading = true;
    errorMsg = '';
    try {
      const params = new URLSearchParams();
      if (scopeStore.isTrainer) {
        params.set('scope', catalogTab);
        if (scopeStore.selectedClientId) {
          params.set('client_id', scopeStore.selectedClientId);
          if (filterByClientEquip) params.set('match_equipment', '1');
          if (assignedOnly) params.set('assigned_only', '1');
        } else if (scopeStore.selectedGroup) {
          params.set('group_id', scopeStore.selectedGroup.id);
          if (assignedOnly) params.set('assigned_only', '1');
        }
      }
      if (searchQuery.trim()) {
        params.set('q', searchQuery.trim());
      }
      const qs = params.toString() ? `?${params.toString()}` : '';
      const res = await apiFetch<{
        workouts: WorkoutView[];
        filtered_by_client: boolean;
        equipment_count: number;
        equipment_catalog?: EquipmentOption[];
      }>(`/api/fitness/workouts${qs}`);
      workouts = res.workouts ?? [];
      clientEquipCount = res.equipment_count ?? 0;
      if (res.equipment_catalog) {
        equipmentCatalog = res.equipment_catalog;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to load workouts';
    } finally {
      loading = false;
    }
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
    errorMsg = '';
    try {
      videoAssetId = await uploadBlob(res.videoBlob);
      if (res.thumbnailBlob) {
        thumbnailAssetId = await uploadBlob(res.thumbnailBlob);
      }
      editProjectJson = res.projectJson as unknown as Record<string, unknown>;
      statusMsg = 'Rendered video & thumbnail uploaded! Complete details below and save.';
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Video upload failed';
    }
  }

  async function handlePhotoUpload(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const files = input.files;
    if (!files || files.length === 0) return;
    uploadingPhotos = true;
    errorMsg = '';
    try {
      const uploaded: string[] = [];
      for (const file of Array.from(files)) {
        const id = await uploadBlob(file);
        uploaded.push(id);
      }
      photoAssetIds = [...photoAssetIds, ...uploaded];
      statusMsg = `Uploaded ${uploaded.length} form photo(s).`;
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Photo upload failed';
    } finally {
      uploadingPhotos = false;
      input.value = '';
    }
  }

  function removePhoto(id: string) {
    photoAssetIds = photoAssetIds.filter((p) => p !== id);
  }

  async function handleAudioUpload(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploadingAudio = true;
    errorMsg = '';
    try {
      audioAssetId = await uploadBlob(file);
      statusMsg = 'Audio coaching clip uploaded.';
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Audio upload failed';
    } finally {
      uploadingAudio = false;
      input.value = '';
    }
  }

  function toggleEquipment(id: string) {
    if (selectedEquipmentIds.includes(id)) {
      selectedEquipmentIds = selectedEquipmentIds.filter((x) => x !== id);
    } else {
      selectedEquipmentIds = [...selectedEquipmentIds, id];
    }
  }

  function toggleAssignedClient(clientId: string) {
    if (assignedClientIds.includes(clientId)) {
      assignedClientIds = assignedClientIds.filter((x) => x !== clientId);
    } else {
      assignedClientIds = [...assignedClientIds, clientId];
    }
  }

  function toggleAssignedGroup(groupId: string) {
    if (assignedGroupIds.includes(groupId)) {
      assignedGroupIds = assignedGroupIds.filter((x) => x !== groupId);
    } else {
      assignedGroupIds = [...assignedGroupIds, groupId];
    }
  }

  function toggleLogExpand(workoutId: string) {
    expandedLogs = { ...expandedLogs, [workoutId]: !expandedLogs[workoutId] };
  }

  async function saveWorkout(e: SubmitEvent) {
    e.preventDefault();
    if (!title.trim() || saving) return;
    saving = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload = {
        title: title.trim(),
        description: description.trim(),
        category: category.trim() || 'Strength',
        difficulty,
        is_global: editingLockedGlobal ? true : isGlobal,
        visibility: editingLockedGlobal || isGlobal ? 'global' : 'private',
        default_sets: Math.max(0, Number(defaultSets) || 0),
        default_reps: Math.max(0, Number(defaultReps) || 0),
        default_weight: Math.max(0, Number(defaultWeight) || 0),
        weight_unit: weightUnit,
        coaching_cues: cuesText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
        equipment_ids: selectedEquipmentIds,
        required_equipment: customEquipmentText
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        video_asset_id: videoAssetId,
        thumbnail_asset_id: thumbnailAssetId,
        photo_asset_ids: photoAssetIds,
        audio_asset_id: audioAssetId,
        assign_all_clients: assignAllClients,
        assigned_client_ids: assignAllClients ? [] : assignedClientIds,
        assigned_group_ids: assignAllClients ? [] : assignedGroupIds,
        edit_project_json: editProjectJson
      };

      if (editingId) {
        await apiFetch(`/api/fitness/workouts/${encodeURIComponent(editingId)}`, {
          method: 'PUT',
          body: JSON.stringify(payload)
        });
        statusMsg = 'Workout updated!';
      } else {
        await apiFetch('/api/fitness/workouts', {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        statusMsg = payload.is_global
          ? 'Workout published to the permanent Global Catalog!'
          : 'Workout saved to your Private Library!';
      }
      resetForm();
      showStudio = false;
      await loadWorkouts();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save workout';
    } finally {
      saving = false;
    }
  }

  async function deleteWorkout(wkt: WorkoutView) {
    errorMsg = '';
    try {
      await apiFetch(`/api/fitness/workouts/${encodeURIComponent(wkt.id)}`, { method: 'DELETE' });
      statusMsg = `Deleted "${wkt.title}".`;
      await loadWorkouts();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to delete workout';
    }
  }

  function formatWeight(weight: number, unit: string): string {
    if (!weight || weight <= 0) return 'Bodyweight';
    return `${weight} ${unit || 'lb'}`;
  }

  function formatLogDate(iso: string): string {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  function visibilitySummary(wkt: WorkoutView): string {
    if (wkt.assign_all_clients) return 'All Clients (auto-includes future)';
    const parts: string[] = [];
    const cCount = wkt.assigned_client_ids?.length ?? 0;
    const gCount = wkt.assigned_group_ids?.length ?? 0;
    if (cCount > 0) parts.push(`${cCount} client${cCount === 1 ? '' : 's'}`);
    if (gCount > 0) parts.push(`${gCount} group${gCount === 1 ? '' : 's'}`);
    return parts.length > 0 ? parts.join(' · ') : 'Unassigned (Trainer only)';
  }

  $effect(() => {
    // Re-fetch when auth, role, scope, tab, or filter flags change.
    void scopeStore.authenticated;
    void scopeStore.role;
    void scopeStore.scope.kind;
    void scopeStore.scope.id;
    void catalogTab;
    void filterByClientEquip;
    void assignedOnly;
    void loadWorkouts();
  });
</script>

<div class="stack">
  <section class="mwap-card row header-bar">
    <div>
      <h1 style="margin:0;">
        {#if scopeStore.isTrainer && scopeStore.selectedClient}
          Workouts — {scopeStore.selectedClient.display_name}
        {:else if scopeStore.isTrainer && scopeStore.selectedGroup}
          Workouts — {scopeStore.selectedGroup.name}
        {:else if scopeStore.isTrainer}
          Workouts Library &amp; Global Catalog
        {:else}
          My Assigned Workouts
        {/if}
      </h1>
      <p class="muted" style="margin:0.2rem 0 0;">
        {#if scopeStore.isTrainer}
          Build reusable workouts with multi-clip video, form photos, audio cues, equipment links, default reps/weight, and client visibility.
        {:else}
          Read-only library of workouts assigned to you, complete with form media and your prior recorded reps &amp; weights.
        {/if}
      </p>
    </div>

    {#if scopeStore.isTrainer}
      <div class="row">
        {#if showStudio}
          <button
            type="button"
            class="mwap-btn"
            onclick={() => {
              showStudio = false;
              resetForm();
            }}
          >
            Close Studio
          </button>
        {:else}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={startNewWorkout}>
            + Create / Record Workout
          </button>
        {/if}
      </div>
    {/if}
  </section>

  <!-- Filter & Search Bar -->
  <section class="mwap-card row filter-bar">
    {#if scopeStore.isTrainer}
      <div class="tab-group" role="tablist" aria-label="Workout catalog filter">
        <button
          type="button"
          role="tab"
          aria-selected={catalogTab === 'all'}
          class="mwap-btn {catalogTab === 'all' ? 'mwap-btn-primary' : ''}"
          onclick={() => (catalogTab = 'all')}
        >
          All
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={catalogTab === 'global'}
          class="mwap-btn {catalogTab === 'global' ? 'mwap-btn-primary' : ''}"
          onclick={() => (catalogTab = 'global')}
        >
          Global Catalog
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={catalogTab === 'private'}
          class="mwap-btn {catalogTab === 'private' ? 'mwap-btn-primary' : ''}"
          onclick={() => (catalogTab = 'private')}
        >
          My Private
        </button>
      </div>
    {/if}

    <form
      class="row search-form"
      onsubmit={(e) => {
        e.preventDefault();
        void loadWorkouts();
      }}
    >
      <input
        class="mwap-input"
        type="search"
        placeholder="Search workouts, equipment, or cues…"
        bind:value={searchQuery}
      />
      <button type="submit" class="mwap-btn">Search</button>
    </form>

    {#if scopeStore.isTrainer && (scopeStore.selectedClient || scopeStore.selectedGroup)}
      <div class="row">
        <label class="toggle-chip">
          <input type="checkbox" bind:checked={assignedOnly} />
          <span>Assigned only</span>
        </label>
        {#if scopeStore.selectedClient}
          <label class="toggle-chip">
            <input type="checkbox" bind:checked={filterByClientEquip} />
            <span>Match equipment ({clientEquipCount})</span>
          </label>
        {/if}
      </div>
    {/if}
  </section>

  {#if errorMsg}
    <section class="mwap-card error-banner" role="alert">{errorMsg}</section>
  {/if}
  {#if statusMsg}
    <section class="mwap-card status-banner" role="status">{statusMsg}</section>
  {/if}

  <!-- Trainer Studio & Editor -->
  {#if showStudio && scopeStore.isTrainer}
    <VideoTimelineEditor onExport={handleStudioExport} />

    <form class="mwap-card stack" onsubmit={saveWorkout}>
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">{editingId ? 'Edit Workout' : 'Workout Details & Media'}</h2>
        {#if editingId}
          <span class="pill">Editing {editingId}</span>
        {/if}
      </div>

      <div class="grid-2">
        <label class="stack">
          <span>Workout Title *</span>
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
        <div class="stack">
          <span>Catalog Scope (Global vs. Private)</span>
          {#if editingLockedGlobal}
            <div class="pill global-pill">Permanent Global Catalog (cannot be unpublished)</div>
          {:else}
            <div class="row">
              <label class="radio-chip">
                <input type="radio" name="catalogScope" checked={!isGlobal} onchange={() => (isGlobal = false)} />
                <span>My Private Library</span>
              </label>
              <label class="radio-chip">
                <input type="radio" name="catalogScope" checked={isGlobal} onchange={() => (isGlobal = true)} />
                <span>Publish to Global Catalog</span>
              </label>
            </div>
            {#if isGlobal}
              <span class="muted">
                Global workouts are shared with all trainers and stay permanently available even if the author leaves.
              </span>
            {/if}
          {/if}
        </div>
      </div>

      <!-- Default Sets, Reps & Weight -->
      <fieldset class="fieldset-box">
        <legend>Default Sets, Reps &amp; Weight</legend>
        <div class="defaults-grid">
          <label class="stack">
            <span>Default Sets</span>
            <input class="mwap-input" type="number" min="0" max="50" bind:value={defaultSets} />
          </label>
          <label class="stack">
            <span>Default Reps</span>
            <input class="mwap-input" type="number" min="0" max="500" bind:value={defaultReps} />
          </label>
          <label class="stack">
            <span>Default Weight</span>
            <input class="mwap-input" type="number" min="0" step="0.5" bind:value={defaultWeight} />
          </label>
          <label class="stack">
            <span>Unit</span>
            <select class="mwap-input" bind:value={weightUnit}>
              <option value="lb">lb</option>
              <option value="kg">kg</option>
            </select>
          </label>
        </div>
      </fieldset>

      <!-- n+1 Equipment Multi-Select Picker -->
      <fieldset class="fieldset-box">
        <legend>Required Equipment (n+1 — leave unselected for Bodyweight)</legend>
        {#if equipmentCatalog.length > 0}
          <div class="picker-grid">
            {#each equipmentCatalog as eq (eq.id)}
              <label class="check-chip {selectedEquipmentIds.includes(eq.id) ? 'selected' : ''}">
                <input
                  type="checkbox"
                  checked={selectedEquipmentIds.includes(eq.id)}
                  onchange={() => toggleEquipment(eq.id)}
                />
                <span>{eq.name}</span>
                <small class="muted">{eq.category}</small>
              </label>
            {/each}
          </div>
        {/if}
        <label class="stack" style="margin-top:0.6rem;">
          <span class="muted">Additional equipment (optional, comma-separated)</span>
          <input class="mwap-input" placeholder="e.g. Resistance Band, Plyo Box" bind:value={customEquipmentText} />
        </label>
      </fieldset>

      <!-- Instructions & Coaching Cues -->
      <label class="stack">
        <span>Text Instructions / Description</span>
        <textarea
          class="mwap-input"
          rows="2"
          placeholder="Step-by-step setup, form instructions, and equipment usage…"
          bind:value={description}
        ></textarea>
      </label>

      <label class="stack">
        <span>Coaching Cues (one per line)</span>
        <textarea
          class="mwap-input"
          rows="3"
          placeholder="Keep chest tall&#10;Control 3-second lowering phase"
          bind:value={cuesText}
        ></textarea>
      </label>

      <!-- Form Photos & Audio Upload -->
      <fieldset class="fieldset-box">
        <legend>Form Media (Video, Pictures &amp; Audio)</legend>
        <div class="grid-2">
          <div class="stack">
            <label class="stack">
              <span>Form Photos (multiple allowed)</span>
              <input
                class="mwap-input"
                type="file"
                accept="image/*"
                multiple
                disabled={uploadingPhotos}
                onchange={handlePhotoUpload}
              />
            </label>
            {#if photoAssetIds.length > 0}
              <div class="photo-strip">
                {#each photoAssetIds as pid (pid)}
                  <div class="photo-thumb-wrap">
                    <img src="/api/media/{encodeURIComponent(pid)}" alt="Workout form preview" class="photo-thumb" />
                    <button
                      type="button"
                      class="thumb-remove"
                      aria-label="Remove photo"
                      onclick={() => removePhoto(pid)}
                    >
                      ×
                    </button>
                  </div>
                {/each}
              </div>
            {/if}
          </div>

          <div class="stack">
            <label class="stack">
              <span>Audio Coaching Clip</span>
              <input
                class="mwap-input"
                type="file"
                accept="audio/*"
                disabled={uploadingAudio}
                onchange={handleAudioUpload}
              />
            </label>
            {#if audioAssetId}
              <div class="row">
                <audio controls src="/api/media/{encodeURIComponent(audioAssetId)}" class="audio-player"></audio>
                <button type="button" class="mwap-btn" onclick={() => (audioAssetId = '')}>Remove Audio</button>
              </div>
            {/if}
            {#if videoAssetId}
              <div class="row">
                <span class="pill">Studio video attached</span>
                <button
                  type="button"
                  class="mwap-btn"
                  onclick={() => {
                    videoAssetId = '';
                    thumbnailAssetId = '';
                  }}
                >
                  Clear Video
                </button>
              </div>
            {/if}
          </div>
        </div>
      </fieldset>

      <!-- Client Visibility Picker -->
      <fieldset class="fieldset-box">
        <legend>Client Visibility</legend>
        <div class="row" style="margin-bottom:0.5rem;">
          <label class="radio-chip">
            <input
              type="radio"
              name="clientVisibility"
              checked={assignAllClients}
              onchange={() => (assignAllClients = true)}
            />
            <span>ALL Clients (auto-adds future clients)</span>
          </label>
          <label class="radio-chip">
            <input
              type="radio"
              name="clientVisibility"
              checked={!assignAllClients}
              onchange={() => (assignAllClients = false)}
            />
            <span>Specific Clients / Groups</span>
          </label>
        </div>

        {#if !assignAllClients}
          <div class="grid-2">
            <div class="stack">
              <strong>Clients</strong>
              {#if scopeStore.myClients.length === 0}
                <span class="muted">No assigned clients yet.</span>
              {:else}
                <div class="picker-grid">
                  {#each scopeStore.myClients as cli (cli.user_id)}
                    <label class="check-chip {assignedClientIds.includes(cli.user_id) ? 'selected' : ''}">
                      <input
                        type="checkbox"
                        checked={assignedClientIds.includes(cli.user_id)}
                        onchange={() => toggleAssignedClient(cli.user_id)}
                      />
                      <span>{cli.display_name}</span>
                    </label>
                  {/each}
                </div>
              {/if}
            </div>

            <div class="stack">
              <strong>Groups</strong>
              {#if allGroups.length === 0}
                <span class="muted">No manual or gym groups yet.</span>
              {:else}
                <div class="picker-grid">
                  {#each allGroups as grp (grp.id)}
                    <label class="check-chip {assignedGroupIds.includes(grp.id) ? 'selected' : ''}">
                      <input
                        type="checkbox"
                        checked={assignedGroupIds.includes(grp.id)}
                        onchange={() => toggleAssignedGroup(grp.id)}
                      />
                      <span>{grp.kind === 'gym' ? `Gym: ${grp.name}` : grp.name}</span>
                    </label>
                  {/each}
                </div>
              {/if}
            </div>
          </div>
        {/if}
      </fieldset>

      <div class="row">
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={saving || uploadingPhotos || uploadingAudio}>
          {#if saving}
            Saving…
          {:else if editingId}
            Save Changes
          {:else if isGlobal}
            Publish to Global Catalog
          {:else}
            Save Private Workout
          {/if}
        </button>
        <button
          type="button"
          class="mwap-btn"
          onclick={() => {
            showStudio = false;
            resetForm();
          }}
        >
          Cancel
        </button>
      </div>
    </form>
  {/if}

  <!-- Workout Cards -->
  {#if loading && workouts.length === 0}
    <section class="mwap-card">
      <p class="muted" style="margin:0;">Loading workouts…</p>
    </section>
  {:else if workouts.length === 0}
    <section class="mwap-card">
      <p class="muted" style="margin:0;">
        {#if scopeStore.isTrainer}
          No workouts match the current filter. Try switching tabs or creating a new workout.
        {:else}
          No workouts have been assigned to you yet. Check back once your trainer shares workouts with you.
        {/if}
      </p>
    </section>
  {:else}
    <section class="grid-2">
      {#each workouts as wkt (wkt.id)}
        <article class="mwap-card stack workout-card">
          <div class="row" style="justify-content:space-between; align-items:flex-start;">
            <div>
              <strong class="workout-title">{wkt.title}</strong>
              <div class="row" style="margin-top:0.25rem;">
                <span class="pill">{wkt.category} · {wkt.difficulty}</span>
                {#if wkt.is_global}
                  <span class="pill global-pill">Global Catalog</span>
                {:else}
                  <span class="pill">Private</span>
                {/if}
              </div>
            </div>

            <div class="defaults-badge">
              <span>{wkt.default_sets || 3}×{wkt.default_reps || 10}</span>
              <span class="muted">{formatWeight(wkt.default_weight, wkt.weight_unit)}</span>
            </div>
          </div>

          {#if wkt.is_global}
            <div class="muted author-line">
              Author: <strong>{wkt.author_name}</strong>
              {#if !wkt.author_active}
                <span class="pill" style="margin-left:0.3rem;">Permanent Archive</span>
              {/if}
            </div>
          {/if}

          <!-- Media: Video, Photos, Audio -->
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

          {#if wkt.photo_asset_ids && wkt.photo_asset_ids.length > 0}
            <div class="photo-strip">
              {#each wkt.photo_asset_ids as pid (pid)}
                <img src="/api/media/{encodeURIComponent(pid)}" alt="{wkt.title} form photo" class="photo-thumb" />
              {/each}
            </div>
          {/if}

          {#if wkt.audio_asset_id}
            <div class="audio-wrap">
              <span class="muted">Audio Coaching Cue</span>
              <audio controls src="/api/media/{encodeURIComponent(wkt.audio_asset_id)}" class="audio-player"></audio>
            </div>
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

          <!-- Required Equipment Pills -->
          <div class="row">
            {#if (wkt.required_equipment ?? []).length === 0}
              <span class="pill">Bodyweight</span>
            {:else}
              {#each wkt.required_equipment ?? [] as eq (eq)}
                <span class="pill">{eq}</span>
              {/each}
            {/if}
          </div>

          <!-- Prior Session Recorded Reps & Weights (Client view & Trainer single-client view) -->
          {#if wkt.prior_logs && wkt.prior_logs.length > 0}
            <div class="prior-logs-box">
              <div class="row" style="justify-content:space-between;">
                <span class="prior-summary">
                  Last Recorded:
                  <strong>
                    {wkt.latest_log?.recorded_sets}×{wkt.latest_log?.recorded_reps} @
                    {formatWeight(wkt.latest_log?.recorded_weight ?? 0, wkt.latest_log?.unit || wkt.weight_unit)}
                  </strong>
                </span>
                <button type="button" class="mwap-btn btn-sm" onclick={() => toggleLogExpand(wkt.id)}>
                  {expandedLogs[wkt.id] ? 'Hide History' : `History (${wkt.prior_logs.length})`}
                </button>
              </div>
              {#if expandedLogs[wkt.id]}
                <ul class="history-list">
                  {#each wkt.prior_logs as entry (entry.id)}
                    <li>
                      <span class="muted">{formatLogDate(entry.recorded_at)}</span>
                      <strong>
                        {entry.recorded_sets}×{entry.recorded_reps} @ {formatWeight(entry.recorded_weight, entry.unit)}
                      </strong>
                      {#if entry.notes}
                        <span class="muted">— {entry.notes}</span>
                      {/if}
                    </li>
                  {/each}
                </ul>
              {/if}
            </div>
          {:else if !scopeStore.isTrainer}
            <div class="muted" style="font-size:0.82rem;">No prior recorded sessions yet — default target shown above.</div>
          {/if}

          <!-- Trainer Footer: Client Visibility + Edit/Delete -->
          {#if scopeStore.isTrainer}
            <div class="row card-footer">
              <span class="muted" style="font-size:0.82rem;">Visibility: {visibilitySummary(wkt)}</span>
              <div class="row">
                {#if wkt.can_edit}
                  <button type="button" class="mwap-btn btn-sm" onclick={() => startEditWorkout(wkt)}>Edit</button>
                {/if}
                {#if wkt.can_delete}
                  <button type="button" class="mwap-btn btn-sm btn-danger" onclick={() => deleteWorkout(wkt)}>
                    Delete
                  </button>
                {/if}
              </div>
            </div>
          {/if}
        </article>
      {/each}
    </section>
  {/if}
</div>

<style>
  .header-bar,
  .filter-bar {
    justify-content: space-between;
  }
  .tab-group {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 0.4rem;
  }
  .search-form {
    flex: 1 1 220px;
    max-width: 380px;
  }
  .search-form input {
    flex: 1;
  }
  .toggle-chip,
  .radio-chip {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.35rem 0.65rem;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface-2);
    font-size: 0.85rem;
    cursor: pointer;
  }
  .fieldset-box {
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    padding: 0.85rem;
    margin: 0;
  }
  .fieldset-box legend {
    font-weight: 600;
    font-size: 0.9rem;
    padding: 0 0.35rem;
  }
  .defaults-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
    gap: 0.75rem;
  }
  .picker-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }
  .check-chip {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    padding: 0.3rem 0.6rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface-2);
    font-size: 0.84rem;
    cursor: pointer;
  }
  .check-chip.selected {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 14%, var(--surface));
  }
  .global-pill {
    border-color: var(--accent);
    color: var(--accent);
  }
  .workout-title {
    font-size: 1.05rem;
  }
  .defaults-badge {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    font-weight: 600;
    font-size: 0.9rem;
    white-space: nowrap;
  }
  .author-line {
    font-size: 0.82rem;
  }
  .wkt-video {
    width: 100%;
    border-radius: var(--r-md);
    background: #0d1117;
    max-height: 240px;
  }
  .photo-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .photo-thumb-wrap {
    position: relative;
  }
  .photo-thumb {
    width: 84px;
    height: 84px;
    object-fit: cover;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
  }
  .thumb-remove {
    position: absolute;
    top: -6px;
    right: -6px;
    width: 22px;
    height: 22px;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--danger);
    font-weight: 700;
    cursor: pointer;
    line-height: 1;
  }
  .audio-wrap {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }
  .audio-player {
    width: 100%;
    max-width: 340px;
    height: 36px;
  }
  .cues-list {
    margin: 0;
    padding-left: 1.2rem;
    font-size: 0.9rem;
  }
  .prior-logs-box {
    border-top: 1px solid var(--border-subtle);
    padding-top: 0.6rem;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }
  .prior-summary {
    font-size: 0.86rem;
  }
  .history-list {
    margin: 0;
    padding-left: 1.1rem;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.84rem;
  }
  .card-footer {
    justify-content: space-between;
    border-top: 1px solid var(--border-subtle);
    padding-top: 0.6rem;
    margin-top: auto;
  }
  .btn-sm {
    min-height: 30px;
    padding: 0.25rem 0.6rem;
    font-size: 0.82rem;
  }
  .btn-danger {
    color: var(--danger);
  }
  .error-banner {
    border-color: var(--danger);
    color: var(--danger);
  }
  .status-banner {
    border-color: var(--accent);
  }
</style>
