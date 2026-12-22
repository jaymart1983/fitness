<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';

  interface Summary {
    workout_count: number;
    program_count: number;
    session_count: number;
    equipment_count: number;
    pending_checks: number;
    comms_providers?: Record<string, string>;
  }

  interface ScheduledSession {
    id: string;
    client_id: string;
    workout_title: string;
    scheduled_date: string;
    sets_reps: string;
    notes: string;
    completed: boolean;
  }

  let summary = $state<Summary | null>(null);
  let sessions = $state<ScheduledSession[]>([]);
  let editBadge = $state('On Track');
  let editNote = $state('');
  let shareTrainerId = $state('');
  let statusSaved = $state('');

  async function loadDashboard(clientId: string) {
    const qs = clientId ? `?client_id=${encodeURIComponent(clientId)}` : '';
    const [sum, sched] = await Promise.all([
      apiFetch<Summary>(`/api/fitness/summary${qs}`),
      apiFetch<{ sessions: ScheduledSession[] }>(`/api/fitness/schedule${qs}`)
    ]);
    summary = sum;
    sessions = sched.sessions ?? [];
  }

  async function saveClientStatus(e: SubmitEvent) {
    e.preventDefault();
    const cli = workspace.selectedClient;
    if (!cli) return;
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(cli.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ status_badge: editBadge, status_note: editNote.trim() })
    });
    statusSaved = 'Status updated!';
    await workspace.refresh();
  }

  async function shareClient() {
    const cli = workspace.selectedClient;
    if (!cli || !shareTrainerId) return;
    await apiFetch(`/api/fitness/clients/${encodeURIComponent(cli.user_id)}/share`, {
      method: 'POST',
      body: JSON.stringify({ trainer_id: shareTrainerId })
    });
    shareTrainerId = '';
    await workspace.refresh();
  }

  async function revokeShare(trainerId: string) {
    const cli = workspace.selectedClient;
    if (!cli) return;
    await apiFetch(
      `/api/fitness/clients/${encodeURIComponent(cli.user_id)}/share/${encodeURIComponent(trainerId)}`,
      { method: 'DELETE' }
    );
    await workspace.refresh();
  }

  async function toggleComplete(ses: ScheduledSession) {
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ completed: !ses.completed })
    });
    await loadDashboard(workspace.effectiveClientId);
  }

  $effect(() => {
    const cid = workspace.effectiveClientId;
    const cli = workspace.selectedClient;
    if (cli) {
      editBadge = cli.status_badge || 'On Track';
      editNote = cli.status_note || '';
    }
    statusSaved = '';
    if (workspace.authenticated) {
      void loadDashboard(cid);
    }
  });
</script>

{#if summary && workspace.me}
  <div class="stack">
    {#if workspace.isTrainer && workspace.selectedClient}
      <!-- Selected Client Focus Header -->
      <section class="mwap-card stack">
        <div class="row" style="justify-content:space-between;">
          <div>
            <h1 style="margin:0;">{workspace.selectedClient.display_name}</h1>
            <p class="muted" style="margin:0.2rem 0 0;">
              {workspace.selectedClient.email || 'No email'} ·
              {workspace.selectedClient.phone_number || 'No phone'}
              {#if workspace.selectedClient.goals}
                · Goal: {workspace.selectedClient.goals}
              {/if}
            </p>
          </div>
          <div class="row">
            <a href="/chat" class="mwap-btn">Message</a>
            <a href="/programs" class="mwap-btn">Build Program</a>
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              onclick={() =>
                workspace.startCall(
                  workspace.selectedClient!.user_id,
                  workspace.selectedClient!.display_name,
                  `Coaching Call with ${workspace.selectedClient!.display_name}`
                )}
            >
              Video Call
            </button>
          </div>
        </div>

        <form class="row" onsubmit={saveClientStatus}>
          <select class="mwap-input" bind:value={editBadge}>
            <option value="On Track">On Track</option>
            <option value="Needs Check-In">Needs Check-In</option>
            <option value="Form Review">Form Review</option>
            <option value="Paused">Paused</option>
          </select>
          <input
            class="mwap-input"
            style="flex:1;min-width:200px;"
            placeholder="Client status note (shown in right roster)…"
            bind:value={editNote}
          />
          <button type="submit" class="mwap-btn">Save Status</button>
          {#if statusSaved}<span class="muted">{statusSaved}</span>{/if}
        </form>

        {#if workspace.selectedClient.is_owner}
          <div class="share-bar row">
            <strong class="muted">Share client with another trainer:</strong>
            <select class="mwap-input" bind:value={shareTrainerId}>
              <option value="">Select trainer…</option>
              {#each workspace.trainers.filter((t) => t.user_id !== workspace.me?.user_id) as tr (tr.user_id)}
                <option value={tr.user_id}>{tr.display_name}</option>
              {/each}
            </select>
            <button type="button" class="mwap-btn" onclick={shareClient} disabled={!shareTrainerId}>Share Access</button>
            {#each workspace.selectedClient.shared_with_trainer_ids ?? [] as tid (tid)}
              <span class="pill">
                Shared: {workspace.trainers.find((t) => t.user_id === tid)?.display_name ?? tid}
                <button type="button" class="x-btn" onclick={() => revokeShare(tid)}>×</button>
              </span>
            {/each}
          </div>
        {/if}
      </section>
    {:else if workspace.isTrainer}
      <!-- Trainer (Me) Global Overview -->
      <section class="mwap-card row" style="justify-content:space-between;">
        <div>
          <h1 style="margin:0;">Trainer Dashboard — {workspace.me.display_name} (Me)</h1>
          <p class="muted" style="margin:0.2rem 0 0;">
            Viewing all clients' programs, schedule, equipment, messages, and full workout library.
            Select any client on the right to focus the workspace on them.
          </p>
        </div>
        <a href="/workouts" class="mwap-btn mwap-btn-primary">Open Video Studio</a>
      </section>
    {:else}
      <!-- Client Dashboard -->
      <section class="mwap-card row" style="justify-content:space-between;">
        <div>
          <h1 style="margin:0;">My Training Plan — {workspace.me.display_name}</h1>
          <p class="muted" style="margin:0.2rem 0 0;">
            Your scheduled workouts, form checks, and direct coaching channel.
          </p>
        </div>
        <button type="button" class="mwap-btn" onclick={() => workspace.switchRole()}>
          Switch to Trainer View
        </button>
      </section>
    {/if}

    <section class="grid-3">
      <a href="/workouts" class="mwap-card stat-card">
        <span class="muted">{workspace.selectedClient ? 'Matched Workouts' : 'Workout Library'}</span>
        <strong>{summary.workout_count}</strong>
      </a>
      <a href="/programs" class="mwap-card stat-card">
        <span class="muted">Scheduled Sessions</span>
        <strong>{summary.session_count}</strong>
      </a>
      <a href="/equipment" class="mwap-card stat-card">
        <span class="muted">Equipment Items</span>
        <strong>{summary.equipment_count}</strong>
      </a>
      <a href="/chat" class="mwap-card stat-card">
        <span class="muted">Pending Form Checks</span>
        <strong>{summary.pending_checks}</strong>
      </a>
    </section>

    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">
          {workspace.selectedClient ? `${workspace.selectedClient.display_name}'s Schedule` : 'Upcoming Schedule'}
        </h2>
        <a href="/programs" class="mwap-btn">Manage Schedule</a>
      </div>
      {#if sessions.length === 0}
        <p class="muted">No sessions scheduled yet.</p>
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

    {#if summary.comms_providers && workspace.isTrainer && !workspace.selectedClient}
      <section class="mwap-card row" style="justify-content:space-between;">
        <div>
          <strong>Connected Messaging Channels</strong>
          <div class="muted">Two-way replies sync into client chats &amp; Notifications</div>
        </div>
        <div class="row">
          {#each Object.entries(summary.comms_providers) as [ch, prov] (ch)}
            <span class="pill">{ch.toUpperCase()}: {prov}</span>
          {/each}
        </div>
      </section>
    {/if}
  </div>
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
  .share-bar {
    padding-top: 0.5rem;
    border-top: 1px solid var(--border-subtle);
  }
  .x-btn {
    border: none;
    background: transparent;
    color: var(--text);
    cursor: pointer;
    margin-left: 0.25rem;
    font-weight: 700;
  }
</style>
