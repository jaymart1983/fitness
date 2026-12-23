<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';

  interface SessionWorkoutItem {
    workout_id: string;
    workout_title: string;
    target_sets: number;
    target_reps: number;
    target_weight: number;
    unit?: string;
  }

  interface WorkListSessionReview {
    session_id: string;
    program_id?: string;
    client_id: string;
    client_name: string;
    workout_title: string;
    scheduled_date: string;
    start_time?: string;
    duration_minutes?: number;
    status?: string;
    primary_workouts?: SessionWorkoutItem[];
  }

  interface WorkListMessageItem {
    thread_id: string;
    client_id: string;
    client_name: string;
    channel: string;
    subject?: string;
    snippet: string;
    priority?: string;
    created_at: string;
    link_url: string;
  }

  interface WorkListProgramReview {
    program_id: string;
    client_id: string;
    client_name: string;
    program_name: string;
    reason: string;
    needs_plan_update: boolean;
    days_since_review: number;
    review_interval_days: number;
  }

  interface WorkListAuxItem {
    id: string;
    kind: string;
    client_id: string;
    client_name: string;
    title: string;
    snippet?: string;
    created_at: string;
    link_url: string;
  }

  interface WorkListResponse {
    horizon_days: number;
    from_date: string;
    to_date: string;
    upcoming_reviews: WorkListSessionReview[];
    reviewed_upcoming_count: number;
    unanswered_messages: WorkListMessageItem[];
    program_reviews_due: WorkListProgramReview[];
    other_tasks: WorkListAuxItem[];
    counts: {
      total: number;
      upcoming_reviews: number;
      unanswered_messages: number;
      program_reviews_due: number;
      other_tasks: number;
    };
  }

  let horizonDays = $state<7 | 14>(14);
  let loading = $state(false);
  let statusMsg = $state('');
  let errorMsg = $state('');
  let busyId = $state('');

  let data = $state<WorkListResponse | null>(null);

  async function loadWorkList() {
    if (!scopeStore.authenticated || !scopeStore.isTrainer) return;
    loading = true;
    errorMsg = '';
    try {
      const params = new URLSearchParams({ days: String(horizonDays) });
      if (scopeStore.scopeQueryString) {
        for (const [k, v] of new URLSearchParams(scopeStore.scopeQueryString)) {
          params.set(k, v);
        }
      }
      data = await apiFetch<WorkListResponse>(`/api/fitness/worklist?${params.toString()}`);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to load work list';
    } finally {
      loading = false;
    }
  }

  async function markSessionReviewed(item: WorkListSessionReview) {
    busyId = item.session_id;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(item.session_id)}/review`, {
        method: 'POST',
        body: JSON.stringify({ reviewed: true })
      });
      statusMsg = `Marked "${item.workout_title}" (${item.client_name}) reviewed.`;
      await loadWorkList();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to mark workout reviewed';
    } finally {
      busyId = '';
    }
  }

  async function markProgramReviewed(item: WorkListProgramReview) {
    busyId = item.program_id;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/programs/${encodeURIComponent(item.program_id)}/review`, {
        method: 'POST',
        body: JSON.stringify({})
      });
      statusMsg = `Marked "${item.program_name}" (${item.client_name}) reviewed.`;
      await loadWorkList();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to mark program reviewed';
    } finally {
      busyId = '';
    }
  }

  $effect(() => {
    void horizonDays;
    void scopeStore.scopeQueryString;
    if (scopeStore.authenticated && scopeStore.isTrainer) {
      void loadWorkList();
    }
  });
</script>

{#if !scopeStore.isTrainer}
  <section class="mwap-card stack">
    <h1 style="margin:0;">Work List</h1>
    <p class="muted" style="margin:0;">Trainer access required.</p>
  </section>
{:else}
  <div class="stack">
    <section class="mwap-card row" style="justify-content:space-between;">
      <div class="row">
        <h1 style="margin:0;">Work List</h1>
        {#if data}
          <span class="pill pill-accent">{data.counts.total} To Do</span>
        {/if}
      </div>
      <div class="row" role="group" aria-label="Lookahead window">
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={horizonDays === 7}
          onclick={() => (horizonDays = 7)}
        >
          Next 7 Days
        </button>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={horizonDays === 14}
          onclick={() => (horizonDays = 14)}
        >
          Next 14 Days
        </button>
      </div>
    </section>

    {#if statusMsg}
      <div class="mwap-card banner-ok" role="status" aria-live="polite">{statusMsg}</div>
    {/if}
    {#if errorMsg}
      <div class="mwap-card banner-err" role="alert">{errorMsg}</div>
    {/if}

    {#if loading && !data}
      <section class="mwap-card"><p class="muted" style="margin:0;">Loading…</p></section>
    {:else if data}
      <!-- 1. Upcoming Scheduled Workouts Needing Trainer Review -->
      <section class="mwap-card stack">
        <div class="row" style="justify-content:space-between;">
          <h2 style="margin:0;">Upcoming Workouts to Review ({data.upcoming_reviews.length})</h2>
          {#if data.reviewed_upcoming_count > 0}
            <span class="pill">{data.reviewed_upcoming_count} Reviewed</span>
          {/if}
        </div>

        {#if data.upcoming_reviews.length === 0}
          <p class="muted" style="margin:0;">All upcoming workouts reviewed.</p>
        {:else}
          <div class="stack" style="gap:0.6rem;">
            {#each data.upcoming_reviews as ses (ses.session_id)}
              <article class="task-row">
                <div class="stack" style="gap:0.2rem;">
                  <div class="row">
                    <strong>{ses.client_name}</strong>
                    <span>— {ses.workout_title}</span>
                    <span class="pill">{ses.scheduled_date}{ses.start_time ? ` · ${ses.start_time}` : ''}</span>
                  </div>
                  {#if ses.primary_workouts && ses.primary_workouts.length > 0}
                    <div class="muted">
                      {ses.primary_workouts
                        .map((w) => `${w.workout_title} (${w.target_sets}×${w.target_reps} @ ${w.target_weight}${w.unit || 'lb'})`)
                        .join(' · ')}
                    </div>
                  {/if}
                </div>
                <div class="row">
                  <a
                    href="/schedule?session_id={encodeURIComponent(ses.session_id)}"
                    class="mwap-btn"
                    onclick={() => scopeStore.selectClient(ses.client_id)}
                  >
                    Inspect
                  </a>
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    disabled={busyId === ses.session_id}
                    onclick={() => markSessionReviewed(ses)}
                  >
                    {busyId === ses.session_id ? 'Saving…' : 'Mark Reviewed'}
                  </button>
                </div>
              </article>
            {/each}
          </div>
        {/if}
      </section>

      <!-- 2. Unanswered Client Messages (Email, SMS, Chat) -->
      <section class="mwap-card stack">
        <h2 style="margin:0;">Messages Needing Reply ({data.unanswered_messages.length})</h2>
        {#if data.unanswered_messages.length === 0}
          <p class="muted" style="margin:0;">No unanswered messages.</p>
        {:else}
          <div class="stack" style="gap:0.6rem;">
            {#each data.unanswered_messages as m (m.thread_id)}
              <article class="task-row">
                <div class="stack" style="gap:0.2rem;">
                  <div class="row">
                    <strong>{m.client_name}</strong>
                    <span class="pill">{m.channel.toUpperCase()}</span>
                    {#if m.priority === 'in_workout' || m.priority === 'high'}
                      <span class="pill pill-warn">{m.priority}</span>
                    {/if}
                  </div>
                  <div class="muted">{m.snippet}</div>
                </div>
                <a
                  href={m.link_url}
                  class="mwap-btn"
                  onclick={() => scopeStore.selectClient(m.client_id)}
                >
                  Reply
                </a>
              </article>
            {/each}
          </div>
        {/if}
      </section>

      <!-- 3. Periodic Program Reviews (90-Day / 3-Month Rule & Goal Updates) -->
      <section class="mwap-card stack">
        <h2 style="margin:0;">Program Reviews Due ({data.program_reviews_due.length})</h2>
        {#if data.program_reviews_due.length === 0}
          <p class="muted" style="margin:0;">No program reviews due.</p>
        {:else}
          <div class="stack" style="gap:0.6rem;">
            {#each data.program_reviews_due as prg (prg.program_id)}
              <article class="task-row">
                <div class="stack" style="gap:0.2rem;">
                  <div class="row">
                    <strong>{prg.client_name}</strong>
                    <span>— {prg.program_name}</span>
                    <span class="pill pill-warn">{prg.reason}</span>
                  </div>
                  <div class="muted">
                    Review cadence: every {prg.review_interval_days} days
                  </div>
                </div>
                <div class="row">
                  <a
                    href="/program"
                    class="mwap-btn"
                    onclick={() => scopeStore.selectClient(prg.client_id)}
                  >
                    Open
                  </a>
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    disabled={busyId === prg.program_id}
                    onclick={() => markProgramReviewed(prg)}
                  >
                    {busyId === prg.program_id ? 'Saving…' : 'Mark Reviewed'}
                  </button>
                </div>
              </article>
            {/each}
          </div>
        {/if}
      </section>

      <!-- 4. Form Checks & Equipment Intake Reviews -->
      {#if data.other_tasks.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">Form Checks &amp; Equipment Scans ({data.other_tasks.length})</h2>
          <div class="stack" style="gap:0.6rem;">
            {#each data.other_tasks as item (item.id)}
              <article class="task-row">
                <div class="stack" style="gap:0.15rem;">
                  <div class="row">
                    <strong>{item.client_name}</strong>
                    <span>— {item.title}</span>
                  </div>
                  {#if item.snippet}
                    <div class="muted">{item.snippet}</div>
                  {/if}
                </div>
                <a
                  href={item.link_url}
                  class="mwap-btn"
                  onclick={() => scopeStore.selectClient(item.client_id)}
                >
                  Review
                </a>
              </article>
            {/each}
          </div>
        </section>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .task-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
  }
  .pill-accent {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-warn {
    border-color: var(--danger);
    color: var(--danger);
  }
  .banner-ok {
    border-color: var(--accent);
  }
  .banner-err {
    border-color: var(--danger);
    color: var(--danger);
  }
</style>
