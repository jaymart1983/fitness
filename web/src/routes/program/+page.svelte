<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';

  interface RecurrenceRule {
    days_of_week?: string[];
    start_time?: string;
    duration_minutes?: number;
    start_date?: string;
    end_date?: string;
    months?: number;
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
    needs_plan_update: boolean;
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

  interface SessionWorkoutItem {
    workout_id: string;
    workout_title: string;
    target_sets: number;
    target_reps: number;
    target_weight: number;
    unit?: string;
  }

  interface ScheduledSession {
    id: string;
    program_id?: string;
    client_id: string;
    workout_id?: string;
    workout_title: string;
    scheduled_date: string;
    start_time?: string;
    duration_minutes?: number;
    status?: string;
    sets_reps?: string;
    notes?: string;
    completed: boolean;
    primary_workouts?: SessionWorkoutItem[];
    optional_workouts?: SessionWorkoutItem[];
  }

  interface ThreadResponse {
    entries: ProgramEntry[];
    programs: Program[];
    sessions: ScheduledSession[];
    needs_plan_review: boolean;
    needs_plan_review_clients: string[];
  }

  const WEEKDAYS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'] as const;

  let loading = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');

  let entries = $state<ProgramEntry[]>([]);
  let programs = $state<Program[]>([]);
  let sessions = $state<ScheduledSession[]>([]);
  let needsPlanReview = $state(false);
  let needsPlanReviewClients = $state<string[]>([]);

  // Client Goal Editor state
  let goalTitle = $state('');
  let goalBody = $state('');
  let savingGoal = $state(false);

  // Trainer Plan + Recurring Schedule Editor state
  let targetClientId = $state('');
  let programName = $state('');
  let planTitle = $state('');
  let planStatement = $state('');
  let includeSchedule = $state(true);
  let selectedDays = $state<string[]>(['Mon', 'Thu']);
  let startTime = $state('09:00');
  let durationMinutes = $state(60);
  let durationValue = $state(12);
  let durationUnit = $state<'weeks' | 'months'>('weeks');
  let startDate = $state(new Date().toISOString().slice(0, 10));
  let savingPlan = $state(false);
  let updatingSchedule = $state(false);

  let activeClientId = $derived(
    scopeStore.isTrainer
      ? scopeStore.selectedClientId || targetClientId
      : (scopeStore.me?.user_id ?? '')
  );

  let activeProgram = $derived.by(() => {
    if (!activeClientId) return programs[0] ?? null;
    return programs.find((p) => p.client_id === activeClientId && p.active) ?? programs.find((p) => p.client_id === activeClientId) ?? null;
  });

  let todayIso = $derived(new Date().toISOString().slice(0, 10));
  let upcomingSessions = $derived(sessions.filter((s) => s.scheduled_date >= todayIso && !s.completed));
  let pastSessions = $derived(sessions.filter((s) => s.scheduled_date < todayIso || s.completed));

  function clientNameFor(cid: string): string {
    if (scopeStore.me?.user_id === cid) return scopeStore.me.display_name;
    return scopeStore.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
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

  function formatRuleSummary(rule?: RecurrenceRule): string {
    if (!rule || !rule.days_of_week?.length) return '';
    const days = rule.days_of_week.join(', ');
    const time = rule.start_time || '09:00';
    const dur = rule.duration_minutes ? `${rule.duration_minutes}m` : '';
    const span = rule.months
      ? `${rule.months} mo`
      : rule.start_date && rule.end_date
        ? `${rule.start_date} to ${rule.end_date}`
        : '';
    return [days, time, dur, span].filter(Boolean).join(' · ');
  }

  function toggleDay(day: string) {
    if (selectedDays.includes(day)) {
      selectedDays = selectedDays.filter((d) => d !== day);
    } else {
      selectedDays = WEEKDAYS.filter((d) => d === day || selectedDays.includes(d));
    }
  }

  function hydrateEditorFromProgram(prog: Program | null) {
    if (!prog) return;
    if (!programName) programName = prog.name || '';
    if (prog.recurrence_rule?.days_of_week?.length) {
      selectedDays = [...prog.recurrence_rule.days_of_week];
      startTime = prog.recurrence_rule.start_time || '09:00';
      durationMinutes = prog.recurrence_rule.duration_minutes || 60;
      if (prog.recurrence_rule.months && prog.recurrence_rule.months > 0) {
        durationUnit = 'months';
        durationValue = prog.recurrence_rule.months;
      } else if (prog.weeks > 0) {
        durationUnit = 'weeks';
        durationValue = prog.weeks;
      }
    }
  }

  async function loadThread() {
    if (!scopeStore.authenticated) return;
    loading = true;
    errorMsg = '';
    try {
      const qs = scopeStore.scopeQueryString ? `?${scopeStore.scopeQueryString}` : '';
      const res = await apiFetch<ThreadResponse>(`/api/fitness/programs/thread${qs}`);
      entries = res.entries ?? [];
      programs = res.programs ?? [];
      sessions = res.sessions ?? [];
      needsPlanReview = Boolean(res.needs_plan_review);
      needsPlanReviewClients = res.needs_plan_review_clients ?? [];

      const matching = activeClientId
        ? programs.find((p) => p.client_id === activeClientId) ?? null
        : programs[0] ?? null;
      hydrateEditorFromProgram(matching);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to load program thread';
    } finally {
      loading = false;
    }
  }

  async function submitClientGoal(e: SubmitEvent) {
    e.preventDefault();
    if (!goalBody.trim() || savingGoal) return;
    savingGoal = true;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch('/api/fitness/programs/goals', {
        method: 'POST',
        body: JSON.stringify({
          client_id: activeClientId || undefined,
          program_id: activeProgram?.id || undefined,
          title: goalTitle.trim() || 'Updated Fitness Goals',
          body: goalBody.trim()
        })
      });
      goalTitle = '';
      goalBody = '';
      statusMsg = 'Goals saved to the top of your Program thread. Your trainer has been notified to review your plan.';
      await loadThread();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save goals';
    } finally {
      savingGoal = false;
    }
  }

  function buildSchedulePayload() {
    const rule: RecurrenceRule = {
      days_of_week: selectedDays,
      start_time: startTime || '09:00',
      duration_minutes: Number(durationMinutes) || 60,
      start_date: startDate || new Date().toISOString().slice(0, 10)
    };
    const payload: {
      recurrence_rule: RecurrenceRule;
      weeks?: number;
      months?: number;
    } = { recurrence_rule: rule };

    if (durationUnit === 'months') {
      rule.months = Math.max(1, Number(durationValue) || 3);
      payload.months = rule.months;
    } else {
      payload.weeks = Math.max(1, Number(durationValue) || 4);
    }
    return payload;
  }

  async function submitTrainerPlan(e: SubmitEvent) {
    e.preventDefault();
    const cid = activeClientId;
    if (!cid || !planStatement.trim() || savingPlan) return;
    if (includeSchedule && selectedDays.length === 0) {
      errorMsg = 'Select at least one weekday for the recurring schedule (or uncheck recurring schedule).';
      return;
    }
    savingPlan = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const sched = includeSchedule ? buildSchedulePayload() : {};
      const res = await apiFetch<{ sessions_created: number; sessions_updated: number }>('/api/fitness/programs/plans', {
        method: 'POST',
        body: JSON.stringify({
          program_id: activeProgram?.id || undefined,
          client_id: cid,
          name: programName.trim() || activeProgram?.name || 'Personal Training Program',
          title: planTitle.trim() || programName.trim() || 'Updated Training Plan',
          statement: planStatement.trim(),
          ...sched
        })
      });
      planTitle = '';
      planStatement = '';
      const schedNote = includeSchedule
        ? ` (${res.sessions_created} created, ${res.sessions_updated} updated future sessions)`
        : '';
      statusMsg = `Training plan published at the top of the thread${schedNote}.`;
      await loadThread();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save training plan';
    } finally {
      savingPlan = false;
    }
  }

  async function updateScheduleNonDestructive() {
    if (!activeProgram || updatingSchedule) return;
    if (selectedDays.length === 0) {
      errorMsg = 'Select at least one weekday to update the recurring schedule.';
      return;
    }
    updatingSchedule = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const sched = buildSchedulePayload();
      const res = await apiFetch<{ sessions_created: number; sessions_updated: number; sessions_removed: number }>(
        `/api/fitness/programs/${encodeURIComponent(activeProgram.id)}/schedule`,
        {
          method: 'PUT',
          body: JSON.stringify(sched)
        }
      );
      statusMsg = `Recurring schedule updated non-destructively: ${res.sessions_updated} future sessions shifted (workouts preserved), ${res.sessions_created} added, ${res.sessions_removed} empty slots removed. Past sessions untouched.`;
      await loadThread();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to update schedule';
    } finally {
      updatingSchedule = false;
    }
  }

  $effect(() => {
    // Re-run whenever scope or authentication changes.
    void scopeStore.scopeQueryString;
    if (scopeStore.isTrainer && !targetClientId && scopeStore.myClients.length > 0) {
      targetClientId = scopeStore.myClients[0].user_id;
    }
    if (scopeStore.authenticated) {
      void loadThread();
    }
  });
</script>

<div class="stack program-page">
  <section class="mwap-card stack">
    <div class="row" style="justify-content:space-between;">
      <div>
        <h1 style="margin:0;">Program</h1>
        <p class="muted" style="margin:0.2rem 0 0;">
          Reverse-chronological Client Goals &amp; Trainer Plan thread with non-destructive recurring schedules.
        </p>
      </div>
      <span class="pill">{scopeStore.scope.label}</span>
    </div>

    {#if errorMsg}
      <div class="banner banner-error" role="alert">{errorMsg}</div>
    {/if}
    {#if statusMsg}
      <div class="banner banner-ok" role="status">{statusMsg}</div>
    {/if}

    {#if scopeStore.isTrainer && needsPlanReview}
      <div class="banner banner-warn" role="status">
        <div class="stack" style="gap:0.45rem;">
          <strong>Client Goals Updated — Plan Review Requested</strong>
          <span>
            {#if scopeStore.selectedClient}
              {scopeStore.selectedClient.display_name} recently updated their goals. Review the latest goal entry below, then publish an updated Plan.
            {:else}
              {needsPlanReviewClients.length} client{needsPlanReviewClients.length === 1 ? '' : 's'} recently updated their goals:
              {needsPlanReviewClients.map(clientNameFor).join(', ')}.
            {/if}
          </span>
          {#if !scopeStore.selectedClient && needsPlanReviewClients.length > 0}
            <div class="row">
              {#each needsPlanReviewClients as cid (cid)}
                <button
                  type="button"
                  class="mwap-btn"
                  onclick={() => scopeStore.selectClient(cid)}
                >
                  Review {clientNameFor(cid)}
                </button>
              {/each}
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </section>

  {#if scopeStore.isTrainer}
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Trainer Plan &amp; Recurring Schedule</h2>
        {#if activeProgram}
          <span class="pill">Active: {activeProgram.name}</span>
        {/if}
      </div>

      <form class="stack" onsubmit={submitTrainerPlan}>
        <div class="grid-2">
          {#if !scopeStore.selectedClient}
            <label class="stack" style="gap:0.3rem;">
              <span class="field-label">Client</span>
              <select class="mwap-input" bind:value={targetClientId} required>
                {#if scopeStore.myClients.length === 0}
                  <option value="">No assigned clients yet</option>
                {/if}
                {#each scopeStore.myClients as cli (cli.user_id)}
                  <option value={cli.user_id}>{cli.display_name}</option>
                {/each}
              </select>
            </label>
          {/if}

          <label class="stack" style="gap:0.3rem;">
            <span class="field-label">Program Name</span>
            <input
              class="mwap-input"
              placeholder="e.g. 12-Week Strength &amp; Conditioning"
              bind:value={programName}
            />
          </label>

          <label class="stack" style="gap:0.3rem;">
            <span class="field-label">Plan Update Heading</span>
            <input
              class="mwap-input"
              placeholder="e.g. Phase 2 — Progressive Overload"
              bind:value={planTitle}
            />
          </label>
        </div>

        <label class="stack" style="gap:0.3rem;">
          <span class="field-label">Tailored Program Statement</span>
          <textarea
            class="mwap-input"
            rows="4"
            required
            placeholder="Write a tailored training plan referencing the client's goals, progression strategy, and weekly focus…"
            bind:value={planStatement}
          ></textarea>
        </label>

        <div class="schedule-box stack">
          <label class="row" style="cursor:pointer;">
            <input type="checkbox" bind:checked={includeSchedule} />
            <strong>Recurring Schedule Rules</strong>
            <span class="muted">(auto-generates future sessions linked to this program)</span>
          </label>

          {#if includeSchedule}
            <div class="stack" style="gap:0.65rem;">
              <div>
                <span class="field-label" style="display:block;margin-bottom:0.35rem;">Days of Week</span>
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
                <label class="stack" style="gap:0.3rem;">
                  <span class="field-label">Start Time</span>
                  <input type="time" class="mwap-input" bind:value={startTime} />
                </label>

                <label class="stack" style="gap:0.3rem;">
                  <span class="field-label">Session Length (min)</span>
                  <input type="number" class="mwap-input" min="15" max="240" step="5" bind:value={durationMinutes} />
                </label>

                <label class="stack" style="gap:0.3rem;">
                  <span class="field-label">Start Date</span>
                  <input type="date" class="mwap-input" bind:value={startDate} />
                </label>
              </div>

              <div class="row">
                <label class="row" style="gap:0.4rem;">
                  <span class="field-label">Duration:</span>
                  <input
                    type="number"
                    class="mwap-input"
                    min="1"
                    max={durationUnit === 'months' ? 12 : 52}
                    bind:value={durationValue}
                    style="width:84px;"
                  />
                </label>
                <select class="mwap-input" bind:value={durationUnit} aria-label="Duration unit">
                  <option value="weeks">Weeks</option>
                  <option value="months">Months</option>
                </select>
              </div>
            </div>
          {/if}
        </div>

        <div class="row">
          <button
            type="submit"
            class="mwap-btn mwap-btn-primary"
            disabled={savingPlan || !activeClientId}
          >
            {savingPlan ? 'Saving Plan…' : 'Save Plan to Top of Thread'}
          </button>

          {#if activeProgram}
            <button
              type="button"
              class="mwap-btn"
              disabled={updatingSchedule || !includeSchedule}
              onclick={updateScheduleNonDestructive}
              title="Updates only future session dates and times without altering workouts already assigned to those sessions"
            >
              {updatingSchedule ? 'Updating Schedule…' : 'Update Future Schedule Only (Non-Destructive)'}
            </button>
          {/if}
        </div>
      </form>
    </section>
  {:else}
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">My Fitness Goals</h2>
        {#if needsPlanReview}
          <span class="pill pill-warn">Trainer review requested</span>
        {/if}
      </div>
      <p class="muted" style="margin:0;">
        Add or update your goals anytime. Your update appears at the top of the thread while keeping all prior goals and trainer plans below, and notifies your trainer to review your plan.
      </p>
      <form class="stack" onsubmit={submitClientGoal}>
        <label class="stack" style="gap:0.3rem;">
          <span class="field-label">Goal Summary</span>
          <input
            class="mwap-input"
            placeholder="e.g. Build strength &amp; run a 5K this spring"
            bind:value={goalTitle}
          />
        </label>
        <label class="stack" style="gap:0.3rem;">
          <span class="field-label">Detailed Goals &amp; Preferences</span>
          <textarea
            class="mwap-input"
            rows="3"
            required
            placeholder="Describe what you want to achieve, schedule availability, or any injuries/constraints…"
            bind:value={goalBody}
          ></textarea>
        </label>
        <div class="row">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingGoal}>
            {savingGoal ? 'Saving Goals…' : 'Update Goals & Notify Trainer'}
          </button>
        </div>
      </form>
    </section>
  {/if}

  <section class="mwap-card stack">
    <div class="row" style="justify-content:space-between;">
      <h2 style="margin:0;">Program History Thread ({entries.length})</h2>
      <span class="muted">Newest at top · Full history preserved below</span>
    </div>

    {#if loading && entries.length === 0}
      <p class="muted">Loading program thread…</p>
    {:else if entries.length === 0}
      <p class="muted">
        No goals or training plans recorded yet.
        {#if scopeStore.isTrainer}
          Publish a plan above or wait for your client to submit their goals.
        {:else}
          Submit your fitness goals above to start your program thread.
        {/if}
      </p>
    {:else}
      <div class="thread-list stack">
        {#each entries as entry, idx (entry.id)}
          <article
            class="thread-card stack"
            class:thread-card-plan={entry.entry_type === 'trainer_plan'}
            class:thread-card-goal={entry.entry_type === 'client_goal'}
          >
            <div class="row" style="justify-content:space-between;">
              <div class="row">
                <span class="pill" class:pill-plan={entry.entry_type === 'trainer_plan'} class:pill-goal={entry.entry_type === 'client_goal'}>
                  {entry.entry_type === 'trainer_plan' ? 'Trainer Plan' : 'Client Goals'}
                </span>
                {#if idx === 0}
                  <span class="pill">Latest</span>
                {/if}
                {#if scopeStore.isTrainer && !scopeStore.selectedClient}
                  <span class="pill">{clientNameFor(entry.client_id)}</span>
                {/if}
              </div>
              <span class="muted">{formatDateTime(entry.created_at)}</span>
            </div>

            {#if entry.title}
              <h3 style="margin:0;font-size:1.02rem;">{entry.title}</h3>
            {/if}

            <p class="thread-body">{entry.body}</p>

            <div class="row" style="justify-content:space-between;">
              <span class="muted">By {entry.author_name}</span>
              {#if entry.recurrence_rule?.days_of_week?.length}
                <span class="pill">Schedule: {formatRuleSummary(entry.recurrence_rule)}</span>
              {/if}
            </div>
          </article>
        {/each}
      </div>
    {/if}
  </section>

  <section class="mwap-card stack">
    <div class="row" style="justify-content:space-between;">
      <div>
        <h2 style="margin:0;">Scheduled Program Workouts ({sessions.length})</h2>
        <p class="muted" style="margin:0.15rem 0 0;">
          {upcomingSessions.length} upcoming · {pastSessions.length} past/completed
        </p>
      </div>
      <a href="/schedule" class="mwap-btn">Open Full Schedule</a>
    </div>

    {#if sessions.length === 0}
      <p class="muted">No recurring sessions generated for this program yet.</p>
    {:else}
      <div class="sessions-list">
        {#each sessions as ses (ses.id)}
          <div class="session-row">
            <div class="stack" style="gap:0.15rem;">
              <div class="row">
                <strong>{ses.scheduled_date}</strong>
                {#if ses.start_time}
                  <span class="pill">{ses.start_time}</span>
                {/if}
                <span>{ses.workout_title || 'Scheduled Session'}</span>
                {#if scopeStore.isTrainer && !scopeStore.selectedClient}
                  <span class="pill">{clientNameFor(ses.client_id)}</span>
                {/if}
              </div>
              <div class="muted">
                {#if ses.primary_workouts?.length}
                  {ses.primary_workouts.length} primary workout{ses.primary_workouts.length === 1 ? '' : 's'}
                {:else if ses.sets_reps}
                  {ses.sets_reps}
                {:else}
                  {ses.duration_minutes ? `${ses.duration_minutes} min session` : 'Ready for workout assignment'}
                {/if}
                {#if ses.notes}
                  · {ses.notes}
                {/if}
              </div>
            </div>
            <span class="pill">{ses.completed ? 'Completed' : ses.status || 'scheduled'}</span>
          </div>
        {/each}
      </div>
    {/if}
  </section>
</div>

<style>
  .field-label {
    font-size: 0.84rem;
    font-weight: 600;
    color: var(--text-muted);
  }
  .banner {
    padding: 0.75rem 0.95rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    font-size: 0.92rem;
  }
  .banner-warn {
    background: color-mix(in srgb, #f59e0b 14%, var(--surface));
    border-color: color-mix(in srgb, #f59e0b 45%, var(--border));
  }
  .banner-ok {
    background: color-mix(in srgb, var(--accent) 12%, var(--surface));
    border-color: color-mix(in srgb, var(--accent) 45%, var(--border));
  }
  .banner-error {
    background: color-mix(in srgb, var(--danger) 12%, var(--surface));
    border-color: color-mix(in srgb, var(--danger) 45%, var(--border));
    color: var(--danger);
  }
  .schedule-box {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-subtle);
    border: 1px solid var(--border-subtle);
  }
  .day-chip {
    min-width: 48px;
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
  .thread-list {
    max-height: 540px;
    overflow-y: auto;
    padding-right: 0.2rem;
  }
  .thread-card {
    padding: 0.9rem 1rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--surface-raised);
    border-left-width: 4px;
  }
  .thread-card-plan {
    border-left-color: var(--accent);
  }
  .thread-card-goal {
    border-left-color: #f59e0b;
  }
  .thread-body {
    margin: 0;
    white-space: pre-wrap;
  }
  .pill-plan {
    background: color-mix(in srgb, var(--accent) 16%, var(--surface));
    border-color: color-mix(in srgb, var(--accent) 45%, var(--border));
  }
  .pill-goal,
  .pill-warn {
    background: color-mix(in srgb, #f59e0b 16%, var(--surface));
    border-color: color-mix(in srgb, #f59e0b 45%, var(--border));
  }
  .sessions-list {
    max-height: 360px;
    overflow-y: auto;
  }
  .session-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.65rem 0.25rem;
    border-bottom: 1px solid var(--border-subtle);
  }
  .session-row:last-child {
    border-bottom: none;
  }
</style>
