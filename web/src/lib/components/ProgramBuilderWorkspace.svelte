<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';

  export interface ProgramGroupWorkout {
    id: string;
    workout_id: string;
    workout_title: string;
    initial_sets: number;
    initial_reps: number;
    initial_weight: number;
    unit: string;
    increment_every_n: number;
    delta_sets: number;
    delta_reps: number;
    delta_weight: number;
    notes?: string;
  }

  export interface ProgramWorkoutGroup {
    id: string;
    program_id: string;
    name: string;
    description?: string;
    sort_order: number;
    workouts: ProgramGroupWorkout[];
    created_at: string;
    updated_at: string;
  }

  export interface ProgramRecurringSchedule {
    id: string;
    program_id: string;
    group_id: string;
    group_name?: string;
    name: string;
    workout_item_ids?: string[];
    days_of_week: string[];
    start_time: string;
    duration_minutes: number;
    interval_weeks: number;
    start_week: number;
    start_date: string;
    end_date?: string;
    weeks: number;
    active: boolean;
    created_at: string;
    updated_at: string;
  }

  export interface ProgramHistoryEvent {
    id: string;
    program_id: string;
    client_id: string;
    actor_id: string;
    actor_name: string;
    event_type: string;
    summary: string;
    details?: Record<string, unknown>;
    created_at: string;
  }

  export interface BuilderProgram {
    id: string;
    client_id: string;
    name: string;
    goal?: string;
    statement?: string;
    weeks: number;
    review_interval_days?: number;
    active: boolean;
    needs_plan_update?: boolean;
  }

  export interface BuilderWorkoutOption {
    id: string;
    title: string;
    category: string;
  }

  type BuilderTab = 'overview' | 'groupings' | 'schedules' | 'history';

  // Clean modular registry designed to grow with future tabs (Food Log, Notifications, Weight Check-ins).
  const EXTENSIBLE_MODULES = [
    { key: 'overview', label: 'Overview', ready: true },
    { key: 'groupings', label: 'Workout Groupings', ready: true },
    { key: 'schedules', label: 'Recurring Schedules', ready: true },
    { key: 'history', label: 'Plan History', ready: true },
    { key: 'food_log', label: 'Food Log', ready: false },
    { key: 'notifications', label: 'Notifications', ready: false },
    { key: 'weight_checkins', label: 'Weight Check-ins', ready: false }
  ] as const;

  const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'] as const;

  let {
    program,
    clientName = '',
    workoutOptions = [],
    onClose,
    onChanged
  }: {
    program: BuilderProgram;
    clientName?: string;
    workoutOptions?: BuilderWorkoutOption[];
    onClose: () => void;
    onChanged?: () => void;
  } = $props();

  let activeTab = $state<BuilderTab>('groupings');
  let loading = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');

  let groups = $state<ProgramWorkoutGroup[]>([]);
  let schedules = $state<ProgramRecurringSchedule[]>([]);
  let history = $state<ProgramHistoryEvent[]>([]);
  let sessionCount = $state(0);

  // Overview form state
  let ovName = $state('');
  let ovStatement = $state('');
  let ovReviewDays = $state(90);
  let ovActive = $state(true);
  let savingOverview = $state(false);

  // Workout Group form state
  let editingGroupId = $state('');
  let showGroupForm = $state(false);
  let grpName = $state('');
  let grpDesc = $state('');
  let grpWorkouts = $state<ProgramGroupWorkout[]>([]);
  let pickGroupWorkoutId = $state('');
  let savingGroup = $state(false);

  // Recurring Schedule form state
  let editingScheduleId = $state('');
  let showScheduleForm = $state(false);
  let rsName = $state('');
  let rsGroupId = $state('');
  let rsSelectedItemIds = $state<string[]>([]);
  let rsDays = $state<string[]>(['Mon', 'Thu']);
  let rsStartTime = $state('09:00');
  let rsDuration = $state(60);
  let rsIntervalWeeks = $state(1);
  let rsStartWeek = $state(1);
  let rsStartDate = $state(new Date().toISOString().slice(0, 10));
  let rsWeeks = $state(12);
  let savingSchedule = $state(false);

  const selectedScheduleGroup = $derived(groups.find((g) => g.id === rsGroupId) ?? null);

  function syncOverviewFromProgram(p: BuilderProgram) {
    ovName = p.name;
    ovStatement = p.statement ?? '';
    ovReviewDays = p.review_interval_days || 90;
    ovActive = p.active;
  }

  function formatDateTime(iso: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString(undefined, {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
      hour: 'numeric',
      minute: '2-digit'
    });
  }

  function previewProgression(w: ProgramGroupWorkout): string {
    const sets = Math.max(1, Number(w.initial_sets) || 1);
    const reps = Math.max(1, Number(w.initial_reps) || 1);
    const wt = Math.max(0, Number(w.initial_weight) || 0);
    const unit = w.unit || 'lb';
    const every = Number(w.increment_every_n) || 0;
    const dSets = Number(w.delta_sets) || 0;
    const dReps = Number(w.delta_reps) || 0;
    const dWt = Number(w.delta_weight) || 0;
    if (every <= 0 || (dSets === 0 && dReps === 0 && dWt === 0)) {
      return `Static: ${sets}×${reps} @ ${wt} ${unit}`;
    }
    const parts: string[] = [];
    if (dSets !== 0) parts.push(`${dSets > 0 ? '+' : ''}${dSets} set`);
    if (dReps !== 0) parts.push(`${dReps > 0 ? '+' : ''}${dReps} rep`);
    if (dWt !== 0) parts.push(`${dWt > 0 ? '+' : ''}${dWt} ${unit}`);
    const s2 = Math.max(1, sets + dSets);
    const r2 = Math.max(1, reps + dReps);
    const w2 = Math.max(0, wt + dWt);
    return `${parts.join(', ')} every ${every} session${every === 1 ? '' : 's'} (Session #${every + 1}: ${s2}×${r2} @ ${w2} ${unit})`;
  }

  async function loadWorkspace() {
    if (!program?.id) return;
    loading = true;
    errorMsg = '';
    try {
      const res = await apiFetch<{
        program: BuilderProgram;
        workout_groups: ProgramWorkoutGroup[];
        recurring_schedules: ProgramRecurringSchedule[];
        history: ProgramHistoryEvent[];
        sessions: unknown[];
      }>(`/api/fitness/programs/${encodeURIComponent(program.id)}/workspace`);
      syncOverviewFromProgram(res.program);
      groups = res.workout_groups ?? [];
      schedules = res.recurring_schedules ?? [];
      history = res.history ?? [];
      sessionCount = (res.sessions ?? []).length;
      if (!pickGroupWorkoutId && workoutOptions.length > 0) {
        pickGroupWorkoutId = workoutOptions[0].id;
      }
      if (!rsGroupId && groups.length > 0) {
        rsGroupId = groups[0].id;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to load program workspace';
    } finally {
      loading = false;
    }
  }

  async function saveOverview(e: SubmitEvent) {
    e.preventDefault();
    if (!ovName.trim() || savingOverview) return;
    savingOverview = true;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/programs/${encodeURIComponent(program.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({
          name: ovName.trim(),
          statement: ovStatement.trim(),
          review_interval_days: Math.max(7, Number(ovReviewDays) || 90),
          active: ovActive
        })
      });
      statusMsg = 'Program overview updated.';
      await loadWorkspace();
      onChanged?.();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save overview';
    } finally {
      savingOverview = false;
    }
  }

  // ---------- Workout Groupings ----------
  function openNewGroup() {
    editingGroupId = '';
    grpName = '';
    grpDesc = '';
    grpWorkouts = [];
    if (workoutOptions.length > 0) pickGroupWorkoutId = workoutOptions[0].id;
    showGroupForm = true;
    errorMsg = '';
  }

  function openEditGroup(g: ProgramWorkoutGroup) {
    editingGroupId = g.id;
    grpName = g.name;
    grpDesc = g.description ?? '';
    grpWorkouts = (g.workouts ?? []).map((w) => ({ ...w }));
    if (workoutOptions.length > 0 && !pickGroupWorkoutId) pickGroupWorkoutId = workoutOptions[0].id;
    showGroupForm = true;
    errorMsg = '';
  }

  function addWorkoutToGroupForm() {
    const wkt = workoutOptions.find((w) => w.id === pickGroupWorkoutId);
    if (!wkt) return;
    grpWorkouts = [
      ...grpWorkouts,
      {
        id: `tmp-${Date.now()}-${grpWorkouts.length}`,
        workout_id: wkt.id,
        workout_title: wkt.title,
        initial_sets: 3,
        initial_reps: 10,
        initial_weight: 0,
        unit: 'lb',
        increment_every_n: 0,
        delta_sets: 0,
        delta_reps: 0,
        delta_weight: 0,
        notes: ''
      }
    ];
  }

  function removeWorkoutFromGroupForm(idx: number) {
    grpWorkouts = grpWorkouts.filter((_, i) => i !== idx);
  }

  async function saveGroupForm(e: SubmitEvent) {
    e.preventDefault();
    if (!grpName.trim() || savingGroup) return;
    savingGroup = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload = {
        name: grpName.trim(),
        description: grpDesc.trim(),
        workouts: grpWorkouts.map((w) => ({
          id: w.id.startsWith('tmp-') ? '' : w.id,
          workout_id: w.workout_id,
          workout_title: w.workout_title,
          initial_sets: Math.max(1, Number(w.initial_sets) || 3),
          initial_reps: Math.max(1, Number(w.initial_reps) || 10),
          initial_weight: Math.max(0, Number(w.initial_weight) || 0),
          unit: w.unit || 'lb',
          increment_every_n: Math.max(0, Number(w.increment_every_n) || 0),
          delta_sets: Number(w.delta_sets) || 0,
          delta_reps: Number(w.delta_reps) || 0,
          delta_weight: Number(w.delta_weight) || 0,
          notes: (w.notes ?? '').trim()
        }))
      };
      if (editingGroupId) {
        await apiFetch(
          `/api/fitness/programs/${encodeURIComponent(program.id)}/groups/${encodeURIComponent(editingGroupId)}`,
          { method: 'PUT', body: JSON.stringify(payload) }
        );
        statusMsg = `Updated workout group "${grpName.trim()}".`;
      } else {
        await apiFetch(`/api/fitness/programs/${encodeURIComponent(program.id)}/groups`, {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        statusMsg = `Created workout group "${grpName.trim()}".`;
      }
      showGroupForm = false;
      await loadWorkspace();
      onChanged?.();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save workout group';
    } finally {
      savingGroup = false;
    }
  }

  async function deleteGroup(g: ProgramWorkoutGroup) {
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(
        `/api/fitness/programs/${encodeURIComponent(program.id)}/groups/${encodeURIComponent(g.id)}`,
        { method: 'DELETE' }
      );
      statusMsg = `Deleted workout group "${g.name}" (recorded in Plan History).`;
      await loadWorkspace();
      onChanged?.();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to delete workout group';
    }
  }

  // ---------- Recurring Schedules ----------
  function openNewSchedule() {
    editingScheduleId = '';
    rsName = '';
    rsGroupId = groups[0]?.id ?? '';
    rsSelectedItemIds = [];
    rsDays = ['Mon', 'Thu'];
    rsStartTime = '09:00';
    rsDuration = 60;
    rsIntervalWeeks = 1;
    rsStartWeek = 1;
    rsStartDate = new Date().toISOString().slice(0, 10);
    rsWeeks = program.weeks || 12;
    showScheduleForm = true;
    errorMsg = '';
  }

  function openEditSchedule(rs: ProgramRecurringSchedule) {
    editingScheduleId = rs.id;
    rsName = rs.name;
    rsGroupId = rs.group_id;
    rsSelectedItemIds = [...(rs.workout_item_ids ?? [])];
    rsDays = [...(rs.days_of_week ?? ['Mon'])];
    rsStartTime = rs.start_time || '09:00';
    rsDuration = rs.duration_minutes || 60;
    rsIntervalWeeks = rs.interval_weeks || 1;
    rsStartWeek = rs.start_week || 1;
    rsStartDate = rs.start_date || new Date().toISOString().slice(0, 10);
    rsWeeks = rs.weeks || 12;
    showScheduleForm = true;
    errorMsg = '';
  }

  function toggleScheduleDay(day: string) {
    if (rsDays.includes(day)) {
      rsDays = rsDays.filter((d) => d !== day);
    } else {
      rsDays = WEEKDAYS.filter((d) => d === day || rsDays.includes(d));
    }
  }

  function toggleScheduleWorkoutItem(itemId: string) {
    if (rsSelectedItemIds.includes(itemId)) {
      rsSelectedItemIds = rsSelectedItemIds.filter((x) => x !== itemId);
    } else {
      rsSelectedItemIds = [...rsSelectedItemIds, itemId];
    }
  }

  async function saveScheduleForm(e: SubmitEvent) {
    e.preventDefault();
    if (!rsGroupId || rsDays.length === 0 || savingSchedule) return;
    savingSchedule = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload = {
        name: rsName.trim(),
        group_id: rsGroupId,
        workout_item_ids: rsSelectedItemIds,
        days_of_week: rsDays,
        start_time: rsStartTime || '09:00',
        duration_minutes: Math.max(15, Number(rsDuration) || 60),
        interval_weeks: Math.max(1, Number(rsIntervalWeeks) || 1),
        start_week: Math.max(1, Number(rsStartWeek) || 1),
        start_date: rsStartDate,
        weeks: Math.max(1, Number(rsWeeks) || 12)
      };
      if (editingScheduleId) {
        const res = await apiFetch<{ sessions_created: number; sessions_updated: number }>(
          `/api/fitness/programs/${encodeURIComponent(program.id)}/recurring-schedules/${encodeURIComponent(editingScheduleId)}`,
          { method: 'PUT', body: JSON.stringify(payload) }
        );
        statusMsg = `Updated recurring schedule (future uncompleted sessions updated: ${res.sessions_updated}, added: ${res.sessions_created}).`;
      } else {
        const res = await apiFetch<{ sessions_created: number }>(
          `/api/fitness/programs/${encodeURIComponent(program.id)}/recurring-schedules`,
          { method: 'POST', body: JSON.stringify(payload) }
        );
        statusMsg = `Created recurring schedule (${res.sessions_created} future sessions materialized).`;
      }
      showScheduleForm = false;
      await loadWorkspace();
      onChanged?.();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save recurring schedule';
    } finally {
      savingSchedule = false;
    }
  }

  async function deleteSchedule(rs: ProgramRecurringSchedule) {
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await apiFetch<{ removed_future: number; preserved_past: number }>(
        `/api/fitness/programs/${encodeURIComponent(program.id)}/recurring-schedules/${encodeURIComponent(rs.id)}`,
        { method: 'DELETE' }
      );
      statusMsg = `Deleted "${rs.name}" (${res.removed_future} future removed, ${res.preserved_past} past/completed kept intact, details saved in Plan History).`;
      await loadWorkspace();
      onChanged?.();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to delete recurring schedule';
    }
  }

  function eventBadgeLabel(evType: string): string {
    switch (evType) {
      case 'program_created':
        return 'Program Created';
      case 'program_updated':
        return 'Program Updated';
      case 'group_created':
        return 'Group Added';
      case 'group_updated':
        return 'Group Updated';
      case 'group_deleted':
        return 'Group Deleted';
      case 'schedule_created':
        return 'Schedule Added';
      case 'schedule_updated':
        return 'Schedule Updated';
      case 'schedule_deleted':
        return 'Schedule Deleted';
      default:
        return evType;
    }
  }

  $effect(() => {
    void program.id;
    syncOverviewFromProgram(program);
    void loadWorkspace();
  });
</script>

<section class="builder-shell mwap-card stack" aria-label="Program Builder Workspace">
  <header class="row builder-header">
    <div class="stack" style="gap:0.2rem;">
      <div class="row">
        <h2 style="margin:0;">{ovName || program.name}</h2>
        {#if clientName}
          <span class="pill">{clientName}</span>
        {/if}
        <span class="pill" class:pill-accent={ovActive}>{ovActive ? 'Active' : 'Inactive'}</span>
        <span class="pill">{groups.length} group{groups.length === 1 ? '' : 's'}</span>
        <span class="pill">{schedules.length} schedule{schedules.length === 1 ? '' : 's'}</span>
        <span class="pill">{sessionCount} session{sessionCount === 1 ? '' : 's'}</span>
      </div>
    </div>
    <button type="button" class="mwap-btn" onclick={onClose}>Back to Programs</button>
  </header>

  <!-- Spacious Extensible Module Bar -->
  <nav class="module-tabs" aria-label="Program builder modules">
    {#each EXTENSIBLE_MODULES as mod (mod.key)}
      {#if mod.ready}
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={activeTab === mod.key}
          onclick={() => (activeTab = mod.key as BuilderTab)}
        >
          {mod.label}
          {#if mod.key === 'groupings' && groups.length > 0}
            <span class="tab-count">{groups.length}</span>
          {:else if mod.key === 'schedules' && schedules.length > 0}
            <span class="tab-count">{schedules.length}</span>
          {:else if mod.key === 'history' && history.length > 0}
            <span class="tab-count">{history.length}</span>
          {/if}
        </button>
      {:else}
        <button type="button" class="mwap-btn module-soon" disabled title="Planned modular extension">
          {mod.label}
        </button>
      {/if}
    {/each}
  </nav>

  {#if errorMsg}
    <div class="banner-err" role="alert">{errorMsg}</div>
  {/if}
  {#if statusMsg}
    <div class="banner-ok" role="status" aria-live="polite">{statusMsg}</div>
  {/if}

  {#if loading && groups.length === 0 && history.length === 0}
    <p class="muted" style="margin:0;">Loading workspace…</p>
  {:else if activeTab === 'overview'}
    <form class="stack workspace-panel" onsubmit={saveOverview}>
      <div class="grid-2">
        <label class="field">
          <span>Program Title</span>
          <input class="mwap-input" required bind:value={ovName} />
        </label>
        <div class="row" style="align-items:flex-end;">
          <label class="field" style="width:160px;">
            <span>Review Every (days)</span>
            <input type="number" min="7" max="365" class="mwap-input" bind:value={ovReviewDays} />
          </label>
          <label class="row" style="padding-bottom:0.45rem;">
            <input type="checkbox" bind:checked={ovActive} />
            <span>Active Program</span>
          </label>
        </div>
      </div>

      <label class="field">
        <span>Program Plan</span>
        <textarea class="mwap-input" rows="5" required bind:value={ovStatement}></textarea>
      </label>

      <div class="row">
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingOverview}>
          {savingOverview ? 'Saving…' : 'Save Overview'}
        </button>
      </div>
    </form>
  {:else if activeTab === 'groupings'}
    <div class="stack workspace-panel">
      <div class="row" style="justify-content:space-between;">
        <h3 style="margin:0;">Workout Groupings &amp; Auto-Progression</h3>
        {#if !showGroupForm}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={openNewGroup}>
            + New Workout Group
          </button>
        {/if}
      </div>

      {#if showGroupForm}
        <form class="sub-card stack" onsubmit={saveGroupForm}>
          <div class="row" style="justify-content:space-between;">
            <strong>{editingGroupId ? 'Edit Workout Group' : 'New Workout Group'}</strong>
            <button type="button" class="mwap-btn" onclick={() => (showGroupForm = false)}>Cancel</button>
          </div>

          <div class="grid-2">
            <label class="field">
              <span>Group Name *</span>
              <input
                class="mwap-input"
                required
                placeholder="e.g. Higher Rep, Lower Weight"
                bind:value={grpName}
              />
            </label>
            <label class="field">
              <span>Description (optional)</span>
              <input
                class="mwap-input"
                placeholder="e.g. Hypertrophy focus, controlled tempo"
                bind:value={grpDesc}
              />
            </label>
          </div>

          <div class="row">
            <select class="mwap-input" style="flex:1;min-width:220px;" bind:value={pickGroupWorkoutId}>
              {#each workoutOptions as w (w.id)}
                <option value={w.id}>{w.title} ({w.category})</option>
              {/each}
            </select>
            <button type="button" class="mwap-btn" onclick={addWorkoutToGroupForm} disabled={!pickGroupWorkoutId}>
              + Add Exercise to Group
            </button>
          </div>

          {#if grpWorkouts.length > 0}
            <div class="stack" style="gap:0.65rem;">
              {#each grpWorkouts as gw, idx (gw.id + '-' + idx)}
                <div class="progression-row stack">
                  <div class="row" style="justify-content:space-between;">
                    <strong>{gw.workout_title}</strong>
                    <button type="button" class="mwap-btn" onclick={() => removeWorkoutFromGroupForm(idx)}>
                      Remove
                    </button>
                  </div>
                  <div class="prog-inputs">
                    <label class="mini-field">
                      <span>Init Sets</span>
                      <input type="number" min="1" class="mwap-input" bind:value={gw.initial_sets} />
                    </label>
                    <label class="mini-field">
                      <span>Init Reps</span>
                      <input type="number" min="1" class="mwap-input" bind:value={gw.initial_reps} />
                    </label>
                    <label class="mini-field">
                      <span>Init Weight</span>
                      <input type="number" min="0" step="2.5" class="mwap-input" bind:value={gw.initial_weight} />
                    </label>
                    <label class="mini-field">
                      <span>Unit</span>
                      <select class="mwap-input" bind:value={gw.unit}>
                        <option value="lb">lb</option>
                        <option value="kg">kg</option>
                      </select>
                    </label>
                    <label class="mini-field">
                      <span>Every X Sess</span>
                      <input type="number" min="0" class="mwap-input" bind:value={gw.increment_every_n} />
                    </label>
                    <label class="mini-field">
                      <span>+Sets</span>
                      <input type="number" class="mwap-input" bind:value={gw.delta_sets} />
                    </label>
                    <label class="mini-field">
                      <span>+Reps</span>
                      <input type="number" class="mwap-input" bind:value={gw.delta_reps} />
                    </label>
                    <label class="mini-field">
                      <span>+Weight</span>
                      <input type="number" step="2.5" class="mwap-input" bind:value={gw.delta_weight} />
                    </label>
                  </div>
                  <div class="muted small-text">{previewProgression(gw)}</div>
                </div>
              {/each}
            </div>
          {/if}

          <div class="row">
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingGroup}>
              {savingGroup ? 'Saving…' : editingGroupId ? 'Save Group Changes' : 'Create Group'}
            </button>
            <button type="button" class="mwap-btn" onclick={() => (showGroupForm = false)}>Cancel</button>
          </div>
        </form>
      {/if}

      {#if groups.length === 0}
        <p class="muted" style="margin:0;">No workout groupings yet.</p>
      {:else}
        <div class="groups-grid">
          {#each groups as g (g.id)}
            <article class="sub-card stack">
              <div class="row" style="justify-content:space-between;align-items:flex-start;">
                <div>
                  <strong>{g.name}</strong>
                  {#if g.description}
                    <div class="muted small-text">{g.description}</div>
                  {/if}
                </div>
                <div class="row">
                  <button type="button" class="mwap-btn" onclick={() => openEditGroup(g)}>Edit</button>
                  <button type="button" class="mwap-btn danger-btn" onclick={() => deleteGroup(g)}>Delete</button>
                </div>
              </div>

              {#if g.workouts.length === 0}
                <span class="muted small-text">No workouts added to this group.</span>
              {:else}
                <div class="stack" style="gap:0.4rem;">
                  {#each g.workouts as gw (gw.id)}
                    <div class="group-item-line">
                      <div>
                        <strong>{gw.workout_title}</strong>
                        <span class="muted">
                          — {gw.initial_sets}×{gw.initial_reps} @ {gw.initial_weight} {gw.unit || 'lb'}
                        </span>
                      </div>
                      <span class="muted small-text">{previewProgression(gw)}</span>
                    </div>
                  {/each}
                </div>
              {/if}
            </article>
          {/each}
        </div>
      {/if}
    </div>
  {:else if activeTab === 'schedules'}
    <div class="stack workspace-panel">
      <div class="row" style="justify-content:space-between;">
        <h3 style="margin:0;">Recurring Schedules</h3>
        {#if !showScheduleForm}
          <button
            type="button"
            class="mwap-btn mwap-btn-primary"
            disabled={groups.length === 0}
            onclick={openNewSchedule}
          >
            + New Recurring Schedule
          </button>
        {/if}
      </div>

      {#if groups.length === 0}
        <p class="muted" style="margin:0;">Create a Workout Group first to link recurring schedules.</p>
      {/if}

      {#if showScheduleForm && groups.length > 0}
        <form class="sub-card stack" onsubmit={saveScheduleForm}>
          <div class="row" style="justify-content:space-between;">
            <strong>{editingScheduleId ? 'Edit Recurring Schedule (Future Sessions Only)' : 'New Recurring Schedule'}</strong>
            <button type="button" class="mwap-btn" onclick={() => (showScheduleForm = false)}>Cancel</button>
          </div>

          <div class="grid-2">
            <label class="field">
              <span>Schedule Name</span>
              <input class="mwap-input" placeholder="e.g. Mon/Thu Hypertrophy" bind:value={rsName} />
            </label>
            <label class="field">
              <span>Workout Group *</span>
              <select
                class="mwap-input"
                bind:value={rsGroupId}
                onchange={() => (rsSelectedItemIds = [])}
                required
              >
                {#each groups as g (g.id)}
                  <option value={g.id}>{g.name} ({g.workouts.length} exercises)</option>
                {/each}
              </select>
            </label>
          </div>

          {#if selectedScheduleGroup && selectedScheduleGroup.workouts.length > 0}
            <div class="stack" style="gap:0.3rem;">
              <span class="field-label">Specific Workouts (leave unchecked to include all in group)</span>
              <div class="row">
                {#each selectedScheduleGroup.workouts as gw (gw.id)}
                  <label class="check-chip {rsSelectedItemIds.includes(gw.id) ? 'selected' : ''}">
                    <input
                      type="checkbox"
                      checked={rsSelectedItemIds.includes(gw.id)}
                      onchange={() => toggleScheduleWorkoutItem(gw.id)}
                    />
                    <span>{gw.workout_title} ({gw.initial_sets}×{gw.initial_reps} @ {gw.initial_weight} {gw.unit})</span>
                  </label>
                {/each}
              </div>
            </div>
          {/if}

          <div class="stack" style="gap:0.35rem;">
            <span class="field-label">Days of Week</span>
            <div class="row">
              {#each WEEKDAYS as day (day)}
                <button
                  type="button"
                  class="day-chip"
                  class:day-chip-active={rsDays.includes(day)}
                  aria-pressed={rsDays.includes(day)}
                  onclick={() => toggleScheduleDay(day)}
                >
                  {day}
                </button>
              {/each}
            </div>
          </div>

          <div class="cadence-grid">
            <label class="field">
              <span>Start Time</span>
              <input type="time" class="mwap-input" bind:value={rsStartTime} required />
            </label>
            <label class="field">
              <span>Duration (min)</span>
              <select class="mwap-input" bind:value={rsDuration}>
                <option value={30}>30 min</option>
                <option value={45}>45 min</option>
                <option value={60}>60 min</option>
                <option value={90}>90 min</option>
                <option value={120}>120 min</option>
              </select>
            </label>
            <label class="field">
              <span>Repeat Every (weeks)</span>
              <input type="number" min="1" max="16" class="mwap-input" bind:value={rsIntervalWeeks} />
            </label>
            <label class="field">
              <span>Start Week</span>
              <input type="number" min="1" max="52" class="mwap-input" bind:value={rsStartWeek} />
            </label>
            <label class="field">
              <span>Start Date</span>
              <input type="date" class="mwap-input" bind:value={rsStartDate} required />
            </label>
            <label class="field">
              <span>Span (weeks)</span>
              <input type="number" min="1" max="52" class="mwap-input" bind:value={rsWeeks} />
            </label>
          </div>

          <div class="row">
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingSchedule || rsDays.length === 0}>
              {savingSchedule ? 'Saving…' : editingScheduleId ? 'Update Future Sessions' : 'Create & Materialize Schedule'}
            </button>
            <button type="button" class="mwap-btn" onclick={() => (showScheduleForm = false)}>Cancel</button>
          </div>
        </form>
      {/if}

      {#if schedules.length === 0}
        <p class="muted" style="margin:0;">No recurring schedules configured yet.</p>
      {:else}
        <div class="stack" style="gap:0.65rem;">
          {#each schedules as rs (rs.id)}
            <article class="sub-card row" style="justify-content:space-between;align-items:flex-start;">
              <div class="stack" style="gap:0.25rem;">
                <div class="row">
                  <strong>{rs.name}</strong>
                  <span class="pill">{rs.group_name || rs.group_id}</span>
                  <span class="pill">Every {rs.interval_weeks} wk{rs.interval_weeks === 1 ? '' : 's'}</span>
                </div>
                <div class="muted small-text">
                  {rs.days_of_week.join(', ')} · {rs.start_time} ({rs.duration_minutes} min) · Start Wk {rs.start_week} · {rs.start_date} – {rs.end_date || `${rs.weeks} wks`}
                </div>
              </div>
              <div class="row">
                <button type="button" class="mwap-btn" onclick={() => openEditSchedule(rs)}>Edit</button>
                <button type="button" class="mwap-btn danger-btn" onclick={() => deleteSchedule(rs)}>Delete</button>
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </div>
  {:else}
    <!-- Running Program History (Chronological, Scrollable) -->
    <div class="stack workspace-panel">
      <h3 style="margin:0;">Plan History ({history.length})</h3>
      {#if history.length === 0}
        <p class="muted" style="margin:0;">No history recorded yet.</p>
      {:else}
        <div class="history-scroll stack">
          {#each history as ev (ev.id)}
            <article class="history-entry stack">
              <div class="row" style="justify-content:space-between;">
                <div class="row">
                  <span class="pill" class:pill-danger={ev.event_type.endsWith('_deleted')}>
                    {eventBadgeLabel(ev.event_type)}
                  </span>
                  <strong>{ev.actor_name}</strong>
                </div>
                <span class="muted small-text">{formatDateTime(ev.created_at)}</span>
              </div>
              <p style="margin:0;">{ev.summary}</p>
            </article>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .builder-shell {
    gap: 1rem;
  }
  .builder-header {
    justify-content: space-between;
    align-items: center;
    padding-bottom: 0.65rem;
    border-bottom: 1px solid var(--border-subtle);
  }
  .module-tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }
  .module-soon {
    opacity: 0.52;
    cursor: not-allowed;
    border-style: dashed;
  }
  .tab-count {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 20px;
    height: 20px;
    padding: 0 0.35rem;
    border-radius: 999px;
    background: color-mix(in srgb, currentColor 15%, transparent);
    font-size: 0.75rem;
  }
  .workspace-panel {
    gap: 0.85rem;
  }
  .sub-card {
    padding: 0.9rem 1rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--surface-2);
    gap: 0.65rem;
  }
  .groups-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
    gap: 0.85rem;
  }
  .progression-row {
    padding: 0.7rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface);
    gap: 0.5rem;
  }
  .prog-inputs {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .cadence-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(145px, 1fr));
    gap: 0.65rem;
  }
  .group-item-line {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    padding: 0.45rem 0.55rem;
    border-radius: var(--r-sm);
    background: var(--surface);
    border: 1px solid var(--border-subtle);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
  }
  .field-label {
    font-size: 0.84rem;
    font-weight: 600;
    color: var(--text-muted);
  }
  .mini-field {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.76rem;
    width: 88px;
  }
  .small-text {
    font-size: 0.82rem;
  }
  .day-chip {
    min-width: 46px;
    min-height: 36px;
    padding: 0.3rem 0.65rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
    font-size: 0.84rem;
    font-weight: 600;
    cursor: pointer;
  }
  .day-chip-active {
    background: var(--accent);
    color: var(--accent-ink);
    border-color: var(--accent);
  }
  .check-chip {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    padding: 0.3rem 0.6rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface);
    font-size: 0.82rem;
    cursor: pointer;
  }
  .check-chip.selected {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 14%, var(--surface));
  }
  .history-scroll {
    max-height: 460px;
    overflow-y: auto;
    padding-right: 0.25rem;
    gap: 0.55rem;
  }
  .history-entry {
    padding: 0.7rem 0.85rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    gap: 0.35rem;
  }
  .pill-accent {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-danger,
  .danger-btn {
    border-color: var(--danger);
    color: var(--danger);
  }
  .banner-ok {
    padding: 0.6rem 0.8rem;
    border-radius: var(--r-md);
    border: 1px solid var(--accent);
    background: color-mix(in srgb, var(--accent) 8%, var(--surface));
  }
  .banner-err {
    padding: 0.6rem 0.8rem;
    border-radius: var(--r-md);
    border: 1px solid var(--danger);
    color: var(--danger);
  }
</style>
