<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
  import ProgramBuilderWorkspace from '$lib/components/ProgramBuilderWorkspace.svelte';

  interface ProgramScheduledWorkout {
    workout_id: string;
    workout_title: string;
    slot_day?: string;
    start_week: number;
    repeat_every_weeks: number;
    default_sets: number;
    default_reps: number;
    default_weight: number;
    unit: string;
    increase_every_n: number;
    increase_amount: number;
  }

  interface RecurrenceRule {
    days_of_week?: string[];
    start_time?: string;
    duration_minutes?: number;
    start_date?: string;
    end_date?: string;
    months?: number;
    workouts?: ProgramScheduledWorkout[];
  }

  interface Program {
    id: string;
    trainer_id: string;
    client_id: string;
    name: string;
    goal: string;
    statement?: string;
    weeks: number;
    recurrence_rule?: RecurrenceRule;
    schedule_workouts?: ProgramScheduledWorkout[];
    workout_groups?: Array<{ id: string; name: string; workouts?: unknown[] }>;
    recurring_schedules?: Array<{ id: string; name: string }>;
    needs_plan_update: boolean;
    review_interval_days?: number;
    last_reviewed_at?: string;
    active: boolean;
    created_at: string;
    updated_at?: string;
  }

  interface ProgramEntry {
    id: string;
    program_id?: string;
    client_id: string;
    trainer_id: string;
    entry_type: 'trainer_plan' | 'client_goal';
    author_id: string;
    author_name: string;
    title?: string;
    body: string;
    recurrence_rule?: RecurrenceRule;
    created_at: string;
  }

  interface WorkoutOption {
    id: string;
    title: string;
    category: string;
  }

  interface ThreadResponse {
    entries: ProgramEntry[];
    programs: Program[];
    needs_plan_review: boolean;
    needs_plan_review_clients: string[];
  }

  const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'] as const;

  let loading = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');

  let entries = $state<ProgramEntry[]>([]);
  let programs = $state<Program[]>([]);
  let workoutOptions = $state<WorkoutOption[]>([]);

  // Client Fitness Goals state (paragraph only — Save + Cancel when editing)
  let goalBody = $state('');
  let editingGoal = $state(false);
  let savingGoal = $state(false);

  // Trainer Add / Edit Program Modal state
  let modalEl = $state<HTMLDialogElement | null>(null);
  let editingProgramId = $state('');
  let formClientId = $state('');
  let formTitle = $state('');
  let formStatement = $state('');
  let formReviewDays = $state(90);
  let includeSchedule = $state(false);
  let selectedDays = $state<string[]>(['Mon', 'Thu']);
  let startTime = $state('09:00');
  let durationMinutes = $state(60);
  let durationValue = $state(16);
  let durationUnit = $state<'weeks' | 'months'>('weeks');
  let startDate = $state(new Date().toISOString().slice(0, 10));
  let scheduleWorkouts = $state<ProgramScheduledWorkout[]>([]);
  let pickWorkoutId = $state('');
  let savingProgram = $state(false);
  let busyProgramId = $state('');
  let builderProgramId = $state('');

  const builderProgram = $derived(programs.find((p) => p.id === builderProgramId) ?? null);

  const clientGoalsEntries = $derived(entries.filter((e) => e.entry_type === 'client_goal'));
  const latestClientGoal = $derived(clientGoalsEntries[0] ?? null);
  const activePrograms = $derived(programs.filter((p) => p.active));
  const inactivePrograms = $derived(programs.filter((p) => !p.active));

  function clientNameFor(cid: string): string {
    if (scopeStore.me?.user_id === cid) return scopeStore.me.display_name;
    return scopeStore.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
  }

  function formatDate(iso?: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  function formatRuleSummary(rule?: RecurrenceRule): string {
    if (!rule || !rule.days_of_week?.length) return '';
    const days = rule.days_of_week.join(', ');
    const time = rule.start_time || '09:00';
    const span = rule.months ? `${rule.months} mo` : rule.start_date && rule.end_date ? `${rule.start_date} – ${rule.end_date}` : '';
    return [days, time, span].filter(Boolean).join(' · ');
  }

  function toggleDay(day: string) {
    if (selectedDays.includes(day)) {
      selectedDays = selectedDays.filter((d) => d !== day);
    } else {
      selectedDays = WEEKDAYS.filter((d) => d === day || selectedDays.includes(d));
    }
  }

  async function loadPage() {
    if (!scopeStore.authenticated) return;
    loading = true;
    errorMsg = '';
    try {
      const qs = scopeStore.scopeQueryString ? `?${scopeStore.scopeQueryString}` : '';
      const [res, wktRes] = await Promise.all([
        apiFetch<ThreadResponse>(`/api/fitness/programs/thread${qs}`),
        scopeStore.isTrainer
          ? apiFetch<{ workouts: WorkoutOption[] }>('/api/fitness/workouts').catch(() => ({ workouts: [] }))
          : Promise.resolve({ workouts: [] })
      ]);
      entries = res.entries ?? [];
      programs = res.programs ?? [];
      workoutOptions = wktRes.workouts ?? [];
      if (!pickWorkoutId && workoutOptions.length > 0) {
        pickWorkoutId = workoutOptions[0].id;
      }
      if (!scopeStore.isTrainer && !editingGoal) {
        goalBody = entries.find((e) => e.entry_type === 'client_goal')?.body ?? scopeStore.me?.goals ?? '';
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to load programs';
    } finally {
      loading = false;
    }
  }

  async function saveClientGoal(e: SubmitEvent) {
    e.preventDefault();
    if (!goalBody.trim() || savingGoal) return;
    savingGoal = true;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch('/api/fitness/programs/goals', {
        method: 'POST',
        body: JSON.stringify({
          body: goalBody.trim()
        })
      });
      editingGoal = false;
      statusMsg = 'Saved.';
      await loadPage();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save goals';
    } finally {
      savingGoal = false;
    }
  }

  function cancelGoalEdit() {
    editingGoal = false;
    goalBody = latestClientGoal?.body ?? scopeStore.me?.goals ?? '';
  }

  function openAddProgramModal() {
    editingProgramId = '';
    formClientId = scopeStore.selectedClientId || scopeStore.myClients[0]?.user_id || '';
    formTitle = '';
    formStatement = '';
    formReviewDays = 90;
    includeSchedule = false;
    selectedDays = ['Mon', 'Tue', 'Thu', 'Fri'];
    startTime = '09:00';
    durationMinutes = 60;
    durationValue = 16;
    durationUnit = 'weeks';
    startDate = new Date().toISOString().slice(0, 10);
    scheduleWorkouts = [];
    if (workoutOptions.length > 0) pickWorkoutId = workoutOptions[0].id;
    errorMsg = '';
    modalEl?.showModal();
  }

  function openEditProgramModal(prog: Program) {
    editingProgramId = prog.id;
    formClientId = prog.client_id;
    formTitle = prog.name;
    formStatement = prog.statement || '';
    formReviewDays = prog.review_interval_days || 90;
    const rule = prog.recurrence_rule;
    includeSchedule = Boolean(rule && rule.days_of_week && rule.days_of_week.length > 0);
    selectedDays = rule?.days_of_week?.length ? [...rule.days_of_week] : ['Mon', 'Thu'];
    startTime = rule?.start_time || '09:00';
    durationMinutes = rule?.duration_minutes || 60;
    startDate = rule?.start_date || new Date().toISOString().slice(0, 10);
    if (rule?.months && rule.months > 0) {
      durationUnit = 'months';
      durationValue = rule.months;
    } else {
      durationUnit = 'weeks';
      durationValue = prog.weeks || 12;
    }
    const rawWkts = prog.schedule_workouts ?? rule?.workouts ?? [];
    scheduleWorkouts = rawWkts.map((w) => ({
      workout_id: w.workout_id,
      workout_title: w.workout_title,
      slot_day: w.slot_day || '',
      start_week: w.start_week || 1,
      repeat_every_weeks: w.repeat_every_weeks || 1,
      default_sets: w.default_sets || 3,
      default_reps: w.default_reps || 10,
      default_weight: w.default_weight || 0,
      unit: w.unit || 'lb',
      increase_every_n: w.increase_every_n || 0,
      increase_amount: w.increase_amount || 0
    }));
    errorMsg = '';
    modalEl?.showModal();
  }

  function closeProgramModal() {
    modalEl?.close();
  }

  function addScheduleWorkoutRow() {
    const wkt = workoutOptions.find((w) => w.id === pickWorkoutId);
    if (!wkt) return;
    scheduleWorkouts = [
      ...scheduleWorkouts,
      {
        workout_id: wkt.id,
        workout_title: wkt.title,
        slot_day: '',
        start_week: 1,
        repeat_every_weeks: 1,
        default_sets: 3,
        default_reps: 10,
        default_weight: 0,
        unit: 'lb',
        increase_every_n: 0,
        increase_amount: 0
      }
    ];
  }

  function removeScheduleWorkoutRow(idx: number) {
    scheduleWorkouts = scheduleWorkouts.filter((_, i) => i !== idx);
  }

  async function saveProgramModal(e: SubmitEvent) {
    e.preventDefault();
    const cid = scopeStore.selectedClientId || formClientId;
    if (!cid || !formTitle.trim() || !formStatement.trim() || savingProgram) return;
    if (includeSchedule && selectedDays.length === 0) {
      errorMsg = 'Select at least one weekday for the schedule.';
      return;
    }
    savingProgram = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload: Record<string, unknown> = {
        program_id: editingProgramId || undefined,
        create_new: !editingProgramId,
        client_id: cid,
        name: formTitle.trim(),
        statement: formStatement.trim(),
        review_interval_days: Number(formReviewDays) || 90
      };
      if (includeSchedule) {
        const rule: RecurrenceRule = {
          days_of_week: selectedDays,
          start_time: startTime || '09:00',
          duration_minutes: Number(durationMinutes) || 60,
          start_date: startDate || new Date().toISOString().slice(0, 10),
          workouts: scheduleWorkouts
        };
        if (durationUnit === 'months') {
          rule.months = Math.max(1, Number(durationValue) || 3);
          payload.months = rule.months;
        } else {
          payload.weeks = Math.max(1, Number(durationValue) || 12);
        }
        payload.recurrence_rule = rule;
        payload.schedule_workouts = scheduleWorkouts;
      }

      const res = await apiFetch<{ program?: Program; sessions_created?: number }>('/api/fitness/programs/plans', {
        method: 'POST',
        body: JSON.stringify(payload)
      });
      closeProgramModal();
      statusMsg = includeSchedule && res.sessions_created
        ? `Program saved (${res.sessions_created} sessions scheduled).`
        : 'Program saved.';
      await loadPage();
      if (!editingProgramId && res.program?.id) {
        builderProgramId = res.program.id;
      }
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save program';
    } finally {
      savingProgram = false;
    }
  }

  async function toggleProgramActive(prog: Program) {
    busyProgramId = prog.id;
    errorMsg = '';
    try {
      await apiFetch(`/api/fitness/programs/${encodeURIComponent(prog.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({ active: !prog.active })
      });
      await loadPage();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to update program status';
    } finally {
      busyProgramId = '';
    }
  }

  async function markProgramReviewed(prog: Program) {
    busyProgramId = prog.id;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/programs/${encodeURIComponent(prog.id)}/review`, {
        method: 'POST',
        body: JSON.stringify({})
      });
      statusMsg = `Marked "${prog.name}" reviewed.`;
      await loadPage();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to mark reviewed';
    } finally {
      busyProgramId = '';
    }
  }

  $effect(() => {
    void scopeStore.scopeQueryString;
    editingGoal = false;
    if (scopeStore.authenticated) {
      void loadPage();
    }
  });
</script>

<div class="stack program-page">
  <section class="mwap-card row" style="justify-content:space-between;">
    <h1 style="margin:0;">Program</h1>
    {#if scopeStore.isTrainer && builderProgram}
    <ProgramBuilderWorkspace
      program={builderProgram}
      clientName={clientNameFor(builderProgram.client_id)}
      {workoutOptions}
      onClose={() => (builderProgramId = '')}
      onChanged={() => void loadPage()}
    />
  {:else if scopeStore.isTrainer}
      <button type="button" class="mwap-btn mwap-btn-primary" onclick={openAddProgramModal}>
        + Add Program
      </button>
    {/if}
  </section>

  {#if errorMsg}
    <div class="mwap-card banner-error" role="alert">{errorMsg}</div>
  {/if}
  {#if statusMsg}
    <div class="mwap-card banner-ok" role="status" aria-live="polite">{statusMsg}</div>
  {/if}

  {#if scopeStore.isTrainer && builderProgram}
    <ProgramBuilderWorkspace
      program={builderProgram}
      clientName={clientNameFor(builderProgram.client_id)}
      {workoutOptions}
      onClose={() => (builderProgramId = '')}
      onChanged={() => void loadPage()}
    />
  {:else if scopeStore.isTrainer}
    <!-- TRAINER PROGRAM LIST VIEW -->
    {#if !loading && programs.length === 0 && (!scopeStore.selectedClient || clientGoalsEntries.length === 0)}
      <!-- Intentionally clean blank state for a new client or no programs yet -->
      {#if !scopeStore.selectedClient}
        <section class="mwap-card">
          <p class="muted" style="margin:0;">No client programs yet.</p>
        </section>
      {/if}
    {:else}
      {#if scopeStore.selectedClient && latestClientGoal}
        <section class="mwap-card stack">
          <div class="row" style="justify-content:space-between;">
            <h2 style="margin:0;">Client Fitness Goals</h2>
            <span class="muted">{formatDate(latestClientGoal.created_at)}</span>
          </div>
          <p class="thread-body">{latestClientGoal.body}</p>
        </section>
      {/if}

      {#if activePrograms.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">{scopeStore.selectedClient ? 'Active Plans' : 'All Client Programs'}</h2>
          <div class="stack" style="gap:0.7rem;">
            {#each (scopeStore.selectedClient ? activePrograms : programs) as prog (prog.id)}
              <article class="prog-card stack">
                <div class="row" style="justify-content:space-between;align-items:flex-start;">
                  <div>
                    <div class="row">
                      <strong>{prog.name}</strong>
                      <span class="pill" class:pill-active={prog.active}>
                        {prog.active ? 'Active' : 'Inactive'}
                      </span>
                      {#if !scopeStore.selectedClient}
                        <span class="pill">{clientNameFor(prog.client_id)}</span>
                      {/if}
                      {#if prog.needs_plan_update}
                        <span class="pill pill-warn">Review Due</span>
                      {/if}
                    </div>
                    {#if prog.workout_groups?.length || prog.recurring_schedules?.length}
                      <div class="muted" style="margin-top:0.2rem;">
                        {prog.workout_groups?.length ?? 0} workout group{(prog.workout_groups?.length ?? 0) === 1 ? '' : 's'}
                        · {prog.recurring_schedules?.length ?? 0} recurring schedule{(prog.recurring_schedules?.length ?? 0) === 1 ? '' : 's'}
                      </div>
                    {/if}
                    {#if prog.recurrence_rule?.days_of_week?.length}
                      <div class="muted" style="margin-top:0.2rem;">
                        {formatRuleSummary(prog.recurrence_rule)}
                        {#if prog.schedule_workouts?.length}
                          · {prog.schedule_workouts.length} scheduled workout{prog.schedule_workouts.length === 1 ? '' : 's'}
                        {/if}
                      </div>
                    {/if}
                  </div>
                  <div class="row">
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      onclick={() => (builderProgramId = prog.id)}
                    >
                      Open Builder
                    </button>
                    <button type="button" class="mwap-btn" onclick={() => openEditProgramModal(prog)}>
                      Quick Edit
                    </button>
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={busyProgramId === prog.id}
                      onclick={() => markProgramReviewed(prog)}
                    >
                      Mark Reviewed
                    </button>
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={busyProgramId === prog.id}
                      onclick={() => toggleProgramActive(prog)}
                    >
                      {prog.active ? 'Set Inactive' : 'Set Active'}
                    </button>
                  </div>
                </div>
                {#if prog.statement}
                  <p class="thread-body">{prog.statement}</p>
                {/if}
              </article>
            {/each}
          </div>
        </section>
      {:else if !scopeStore.selectedClient && programs.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">All Client Programs</h2>
          <div class="stack" style="gap:0.7rem;">
            {#each programs as prog (prog.id)}
              <article class="prog-card stack">
                <div class="row" style="justify-content:space-between;">
                  <div class="row">
                    <strong>{prog.name}</strong>
                    <span class="pill">Inactive</span>
                    <span class="pill">{clientNameFor(prog.client_id)}</span>
                  </div>
                  <div class="row">
                    <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => (builderProgramId = prog.id)}>
                      Open Builder
                    </button>
                    <button type="button" class="mwap-btn" onclick={() => openEditProgramModal(prog)}>Quick Edit</button>
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={busyProgramId === prog.id}
                      onclick={() => toggleProgramActive(prog)}
                    >
                      Set Active
                    </button>
                  </div>
                </div>
                {#if prog.statement}
                  <p class="thread-body">{prog.statement}</p>
                {/if}
              </article>
            {/each}
          </div>
        </section>
      {/if}

      {#if scopeStore.selectedClient && inactivePrograms.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">Inactive Plans</h2>
          <div class="stack" style="gap:0.7rem;">
            {#each inactivePrograms as prog (prog.id)}
              <article class="prog-card stack prog-inactive">
                <div class="row" style="justify-content:space-between;">
                  <div class="row">
                    <strong>{prog.name}</strong>
                    <span class="pill">Inactive</span>
                  </div>
                  <div class="row">
                    <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => (builderProgramId = prog.id)}>
                      Open Builder
                    </button>
                    <button type="button" class="mwap-btn" onclick={() => openEditProgramModal(prog)}>Quick Edit</button>
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={busyProgramId === prog.id}
                      onclick={() => toggleProgramActive(prog)}
                    >
                      Set Active
                    </button>
                  </div>
                </div>
                {#if prog.statement}
                  <p class="thread-body">{prog.statement}</p>
                {/if}
              </article>
            {/each}
          </div>
        </section>
      {/if}
    {/if}

    <!-- Add / Edit Program Native Dialog -->
    <dialog bind:this={modalEl} class="mwap-dlg" aria-labelledby="prog-dlg-title">
      <form class="stack" onsubmit={saveProgramModal}>
        <div class="row" style="justify-content:space-between;">
          <h2 id="prog-dlg-title" style="margin:0;">
            {editingProgramId ? 'Edit Program' : 'Add Program'}
          </h2>
          <button type="button" class="mwap-btn" onclick={closeProgramModal}>Close</button>
        </div>

        {#if !scopeStore.selectedClient && !editingProgramId}
          <label class="stack" style="gap:0.3rem;">
            <span class="field-label">Client</span>
            <select class="mwap-input" bind:value={formClientId} required>
              <option value="">Select client…</option>
              {#each scopeStore.myClients as cli (cli.user_id)}
                <option value={cli.user_id}>{cli.display_name}</option>
              {/each}
            </select>
          </label>
        {/if}

        <label class="stack" style="gap:0.3rem;">
          <span class="field-label">Title</span>
          <input
            class="mwap-input"
            required
            placeholder="Program title"
            bind:value={formTitle}
          />
        </label>

        <label class="stack" style="gap:0.3rem;">
          <span class="field-label">Program Plan</span>
          <textarea
            class="mwap-input"
            rows="4"
            required
            placeholder="Write the training plan…"
            bind:value={formStatement}
          ></textarea>
        </label>

        <div class="row" style="justify-content:space-between;">
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={includeSchedule}
            onclick={() => (includeSchedule = !includeSchedule)}
          >
            {includeSchedule ? '✓ Schedule Included' : '+ Add Schedule'}
          </button>

          <label class="row" style="gap:0.4rem;">
            <span class="field-label">Review every</span>
            <input
              type="number"
              class="mwap-input"
              min="7"
              max="365"
              bind:value={formReviewDays}
              style="width:76px;"
            />
            <span class="muted">days</span>
          </label>
        </div>

        {#if includeSchedule}
          <div class="schedule-box stack">
            <div>
              <span class="field-label" style="display:block;margin-bottom:0.35rem;">Days</span>
              <div class="row">
                {#each WEEKDAYS as day (day)}
                  <button
                    type="button"
                    class="day-chip"
                    class:day-chip-active={selectedDays.includes(day)}
                    aria-pressed={selectedDays.includes(day)}
                    onclick={() => toggleDay(day)}
                  >
                    {day}
                  </button>
                {/each}
              </div>
            </div>

            <div class="grid-3">
              <label class="stack" style="gap:0.25rem;">
                <span class="field-label">Start Time</span>
                <input type="time" class="mwap-input" bind:value={startTime} />
              </label>
              <label class="stack" style="gap:0.25rem;">
                <span class="field-label">Minutes</span>
                <input type="number" class="mwap-input" min="15" max="240" step="5" bind:value={durationMinutes} />
              </label>
              <label class="stack" style="gap:0.25rem;">
                <span class="field-label">Start Date</span>
                <input type="date" class="mwap-input" bind:value={startDate} />
              </label>
            </div>

            <div class="row">
              <label class="row" style="gap:0.4rem;">
                <span class="field-label">Length</span>
                <input
                  type="number"
                  class="mwap-input"
                  min="1"
                  max={durationUnit === 'months' ? 12 : 52}
                  bind:value={durationValue}
                  style="width:80px;"
                />
              </label>
              <select class="mwap-input" bind:value={durationUnit} aria-label="Duration unit">
                <option value="weeks">Weeks</option>
                <option value="months">Months</option>
              </select>
            </div>

            <!-- Prepopulated Workouts + Rotation & Auto-Progression Rules -->
            <div class="stack" style="gap:0.5rem;">
              <strong class="field-label">Prepopulated Workouts &amp; Progression</strong>
              <div class="row">
                <select class="mwap-input" style="flex:1;min-width:180px;" bind:value={pickWorkoutId}>
                  {#each workoutOptions as w (w.id)}
                    <option value={w.id}>{w.title} ({w.category})</option>
                  {/each}
                </select>
                <button type="button" class="mwap-btn" onclick={addScheduleWorkoutRow} disabled={!pickWorkoutId}>
                  + Add Workout
                </button>
              </div>

              {#each scheduleWorkouts as sw, idx (sw.workout_id + '-' + idx)}
                <div class="sw-row stack">
                  <div class="row" style="justify-content:space-between;">
                    <strong>{sw.workout_title}</strong>
                    <button type="button" class="mwap-btn" onclick={() => removeScheduleWorkoutRow(idx)}>
                      Remove
                    </button>
                  </div>
                  <div class="row">
                    <label class="mini-field">
                      <span>Day</span>
                      <select class="mwap-input" bind:value={sw.slot_day}>
                        <option value="">All</option>
                        {#each selectedDays as d (d)}
                          <option value={d}>{d}</option>
                        {/each}
                      </select>
                    </label>
                    <label class="mini-field">
                      <span>Start Wk</span>
                      <input type="number" min="1" max="52" class="mwap-input" bind:value={sw.start_week} />
                    </label>
                    <label class="mini-field">
                      <span>Repeat (wks)</span>
                      <input type="number" min="1" max="16" class="mwap-input" bind:value={sw.repeat_every_weeks} />
                    </label>
                    <label class="mini-field">
                      <span>Sets</span>
                      <input type="number" min="1" class="mwap-input" bind:value={sw.default_sets} />
                    </label>
                    <label class="mini-field">
                      <span>Reps</span>
                      <input type="number" min="1" class="mwap-input" bind:value={sw.default_reps} />
                    </label>
                    <label class="mini-field">
                      <span>Weight</span>
                      <input type="number" min="0" step="2.5" class="mwap-input" bind:value={sw.default_weight} />
                    </label>
                    <label class="mini-field">
                      <span>+Weight</span>
                      <input type="number" min="0" step="2.5" class="mwap-input" bind:value={sw.increase_amount} />
                    </label>
                    <label class="mini-field">
                      <span>Every N</span>
                      <input type="number" min="0" class="mwap-input" bind:value={sw.increase_every_n} />
                    </label>
                  </div>
                </div>
              {/each}
            </div>
          </div>
        {/if}

        <div class="row" style="justify-content:flex-end;">
          <button type="button" class="mwap-btn" onclick={closeProgramModal}>Cancel</button>
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingProgram}>
            {savingProgram ? 'Saving…' : 'Save Program'}
          </button>
        </div>
      </form>
    </dialog>
  {:else}
    <!-- CLIENT VIEW: Clean paragraph-only Fitness Goals (Save / Cancel) + Active Program -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Fitness Goals</h2>
        {#if latestClientGoal && !editingGoal}
          <button type="button" class="mwap-btn" onclick={() => (editingGoal = true)}>
            Edit
          </button>
        {/if}
      </div>

      {#if !latestClientGoal || editingGoal}
        <form class="stack" onsubmit={saveClientGoal}>
          <textarea
            class="mwap-input"
            rows="4"
            required
            placeholder="Write your fitness goals…"
            bind:value={goalBody}
            aria-label="Fitness goals"
          ></textarea>
          <div class="row">
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingGoal || !goalBody.trim()}>
              {savingGoal ? 'Saving…' : 'Save'}
            </button>
            {#if editingGoal}
              <button type="button" class="mwap-btn" onclick={cancelGoalEdit}>Cancel</button>
            {/if}
          </div>
        </form>
      {:else}
        <p class="thread-body">{latestClientGoal.body}</p>
      {/if}
    </section>

    {#if activePrograms.length > 0}
      <section class="mwap-card stack">
        <h2 style="margin:0;">My Program</h2>
        {#each activePrograms as prog (prog.id)}
          <article class="prog-card stack">
            <div class="row" style="justify-content:space-between;">
              <strong>{prog.name}</strong>
              {#if prog.recurrence_rule?.days_of_week?.length}
                <span class="pill">{formatRuleSummary(prog.recurrence_rule)}</span>
              {/if}
            </div>
            {#if prog.statement}
              <p class="thread-body">{prog.statement}</p>
            {/if}
          </article>
        {/each}
      </section>
    {/if}
  {/if}
</div>

<style>
  .field-label {
    font-size: 0.84rem;
    font-weight: 600;
    color: var(--text-muted);
  }
  .banner-ok {
    border-color: var(--accent);
  }
  .banner-error {
    border-color: var(--danger);
    color: var(--danger);
  }
  .prog-card {
    padding: 0.9rem 1rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--surface-2);
  }
  .prog-inactive {
    opacity: 0.72;
  }
  .pill-active {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-warn {
    border-color: var(--danger);
    color: var(--danger);
  }
  .thread-body {
    margin: 0;
    white-space: pre-wrap;
  }
  .mwap-dlg {
    width: min(720px, calc(100vw - 2rem));
    max-height: calc(100vh - 2rem);
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--r-lg);
    background: var(--surface);
    color: var(--text);
    padding: 1.2rem;
  }
  .mwap-dlg::backdrop {
    background: rgba(0, 0, 0, 0.5);
  }
  .schedule-box {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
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
  .sw-row {
    padding: 0.65rem;
    border-radius: var(--r-md);
    background: var(--surface);
    border: 1px solid var(--border-subtle);
    gap: 0.5rem;
  }
  .mini-field {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.76rem;
    width: 82px;
  }
</style>
