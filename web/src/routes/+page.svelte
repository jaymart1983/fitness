<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';

  interface Summary {
    profile: {
      user_id: string;
      display_name: string;
      email: string;
      role: 'trainer' | 'client';
      phone_number: string;
      available_for_calls: boolean;
      ai_auto_reply: boolean;
    };
    workout_count: number;
    program_count: number;
    session_count: number;
    equipment_count: number;
    pending_checks: number;
    comms_providers?: Record<string, string>;
  }

  interface ScheduledSession {
    id: string;
    workout_title: string;
    scheduled_date: string;
    sets_reps: string;
    notes: string;
    completed: boolean;
  }

  let summary = $state<Summary | null>(null);
  let sessions = $state<ScheduledSession[]>([]);
  let unauth = $state(false);

  async function loadDashboard() {
    try {
      const [sum, sched] = await Promise.all([
        apiFetch<Summary>('/api/fitness/summary'),
        apiFetch<{ sessions: ScheduledSession[] }>('/api/fitness/schedule')
      ]);
      summary = sum;
      sessions = sched.sessions ?? [];
      unauth = false;
    } catch {
      unauth = true;
    }
  }

  async function toggleRole() {
    if (!summary) return;
    const nextRole = summary.profile.role === 'trainer' ? 'client' : 'trainer';
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(summary.profile.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ role: nextRole })
    });
    await loadDashboard();
  }

  async function toggleComplete(ses: ScheduledSession) {
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ completed: !ses.completed })
    });
    await loadDashboard();
  }

  $effect(() => {
    void loadDashboard();
  });
</script>

{#if unauth}
  <section class="mwap-card stack">
    <h1>Welcome to Fitness</h1>
    <p class="muted">
      Sign in with Google to access your workout library, training programs, AI equipment profile,
      form check evaluations, two-way SMS/Email reminders, and live video coaching sessions.
    </p>
    <div class="row">
      <a href="/auth/google/start" class="mwap-btn mwap-btn-primary">Sign in with Google</a>
    </div>
  </section>
{:else if summary}
  <div class="stack">
    <section class="mwap-card row" style="justify-content:space-between;">
      <div>
        <h1 style="margin:0;">Hi, {summary.profile.display_name || summary.profile.email}</h1>
        <p class="muted" style="margin:0.25rem 0 0;">
          Signed in as <strong>{summary.profile.role}</strong> ·
          {summary.profile.available_for_calls ? 'Available for live video calls' : 'Away from video calls'}
        </p>
      </div>
      <div class="row">
        <button type="button" class="mwap-btn" onclick={toggleRole}>
          Switch to {summary.profile.role === 'trainer' ? 'Client' : 'Trainer'} View
        </button>
        <a href="/workouts" class="mwap-btn mwap-btn-primary">Open Video Studio</a>
      </div>
    </section>

    <section class="grid-3">
      <a href="/workouts" class="mwap-card stat-card">
        <span class="muted">Workout Library</span>
        <strong>{summary.workout_count}</strong>
      </a>
      <a href="/programs" class="mwap-card stat-card">
        <span class="muted">Scheduled Sessions</span>
        <strong>{summary.session_count}</strong>
      </a>
      <a href="/equipment" class="mwap-card stat-card">
        <span class="muted">Client Equipment Items</span>
        <strong>{summary.equipment_count}</strong>
      </a>
      <a href="/chat" class="mwap-card stat-card">
        <span class="muted">Pending Form Checks</span>
        <strong>{summary.pending_checks}</strong>
      </a>
    </section>

    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Upcoming Training Schedule</h2>
        <a href="/programs" class="mwap-btn">Manage Schedule</a>
      </div>
      {#if sessions.length === 0}
        <p class="muted">
          No sessions scheduled yet. Head to <a href="/programs">Programs</a> to assign workouts from the library.
        </p>
      {:else}
        {#each sessions as ses (ses.id)}
          <div class="session-row">
            <div>
              <strong>{ses.workout_title}</strong>
              <div class="muted">{ses.scheduled_date} · {ses.sets_reps || 'Custom sets/reps'}</div>
              {#if ses.notes}<div class="muted">{ses.notes}</div>{/if}
            </div>
            <div class="row">
              <a href="/chat" class="mwap-btn">Form Check / Chat</a>
              <button
                type="button"
                class="mwap-btn"
                class:mwap-btn-primary={!ses.completed}
                onclick={() => toggleComplete(ses)}
              >
                {ses.completed ? 'Completed' : 'Mark Done'}
              </button>
            </div>
          </div>
        {/each}
      {/if}
    </section>

    {#if summary.comms_providers}
      <section class="mwap-card row" style="justify-content:space-between;">
        <div>
          <strong>Connected Messaging Channels</strong>
          <div class="muted">Two-way replies automatically sync into Chat &amp; Trainer AI Assistant</div>
        </div>
        <div class="row">
          {#each Object.entries(summary.comms_providers) as [ch, prov] (ch)}
            <span class="pill">{ch.toUpperCase()}: {prov}</span>
          {/each}
        </div>
      </section>
    {/if}
  </div>
{:else}
  <p class="muted">Loading Fitness dashboard…</p>
{/if}

<style>
  .stat-card {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    color: var(--text);
  }
  .stat-card strong {
    font-size: 1.75rem;
  }
  .session-row {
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
</style>
