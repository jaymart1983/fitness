<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { apiFetch } from '$lib/mwap/api.js';
  import { createStreamHub } from '$lib/mwap/stream.js';
  import VideoCallOverlay from '$lib/mwap/components/VideoCallOverlay.svelte';
  import { workspace, type TrainerNotification } from '$lib/fitness.svelte.js';

  let { children }: { children: Snippet } = $props();

  let notifOpen = $state(false);
  let showAddClient = $state(false);
  let newClientName = $state('');
  let newClientEmail = $state('');
  let newClientPhone = $state('');
  let newClientGoals = $state('');
  let newClientBadge = $state('On Track');
  let newClientNote = $state('');
  let addingClient = $state(false);

  async function addClient(e: SubmitEvent) {
    e.preventDefault();
    if (!newClientName.trim() || addingClient) return;
    addingClient = true;
    try {
      const res = await apiFetch<{ client: { user_id: string } }>('/api/fitness/clients', {
        method: 'POST',
        body: JSON.stringify({
          display_name: newClientName.trim(),
          email: newClientEmail.trim(),
          phone_number: newClientPhone.trim(),
          goals: newClientGoals.trim(),
          status_badge: newClientBadge,
          status_note: newClientNote.trim()
        })
      });
      newClientName = '';
      newClientEmail = '';
      newClientPhone = '';
      newClientGoals = '';
      newClientNote = '';
      showAddClient = false;
      await workspace.refresh();
      if (res.client?.user_id) {
        workspace.selectClient(res.client.user_id);
      }
    } finally {
      addingClient = false;
    }
  }

  async function openNotification(n: TrainerNotification) {
    notifOpen = false;
    workspace.selectClient(n.client_id);
    await goto('/chat');
  }

  async function triggerVideoCall() {
    if (!workspace.me) return;
    if (workspace.isTrainer) {
      const target = workspace.selectedClient;
      if (!target) return;
      await workspace.startCall(target.user_id, target.display_name, `Coaching Session with ${target.display_name}`);
    } else {
      await workspace.startCall(
        workspace.me.trainer_id || 'trainer-default',
        'Trainer',
        'Live Form / Equipment Check'
      );
    }
  }

  $effect(() => {
    void workspace.refresh();
    const hub = createStreamHub();
    const unsub = hub.subscribe((ev) => {
      if (ev.type === 'chat.message' || ev.type === 'chat.draft') {
        void workspace.refresh();
      }
    });
    return () => {
      unsub();
      hub.close();
    };
  });
</script>

{#if !workspace.loaded}
  <div class="auth-center">
    <p class="muted">Loading Fitness…</p>
  </div>
{:else if !workspace.authenticated || !workspace.me}
  <div class="auth-center">
    <section class="mwap-card auth-card stack">
      <h1 style="margin:0;">Fitness</h1>
      <p class="muted" style="margin:0;">
        Sign in with Google to access your coaching studio, workout library, AI equipment profile,
        two-way SMS &amp; Email reminders, and live video sessions.
      </p>
      <a href="/auth/google/start" class="mwap-btn mwap-btn-primary">Sign in with Google</a>
    </section>
  </div>
{:else}
  <div class="shell">
    <header class="topbar mwap-card">
      <div class="brand-row">
        <a href="/" class="brand">Fitness</a>
        {#if workspace.isTrainer}
          <span class="pill scope-pill">
            {workspace.selectedClient ? `Client: ${workspace.selectedClient.display_name}` : 'Trainer (Me — All)'}
          </span>
        {:else}
          <span class="pill">Client</span>
        {/if}
      </div>

      <nav class="nav-links" aria-label="Main navigation">
        <a href="/">{workspace.isTrainer ? (workspace.selectedClient ? 'Overview' : 'Dashboard') : 'My Plan'}</a>
        <a href="/chat">{workspace.isTrainer && !workspace.selectedClient ? 'All Messages' : 'Messages & Form'}</a>
        <a href="/programs">{workspace.isTrainer && !workspace.selectedClient ? 'All Programs & Schedule' : 'Program & Schedule'}</a>
        <a href="/equipment">{workspace.isTrainer && !workspace.selectedClient ? 'All Equipment' : 'Equipment'}</a>
        <a href="/workouts">{workspace.isTrainer && workspace.selectedClient ? 'Matched Workouts' : 'All Workouts'}</a>
        <a href="/reminders">Reminders</a>
      </nav>

      <div class="global-actions">
        {#if workspace.isTrainer}
          <div class="notif-wrap">
            <button
              type="button"
              class="mwap-btn"
              onclick={() => (notifOpen = !notifOpen)}
              aria-expanded={notifOpen}
            >
              Notifications
              {#if workspace.notifications.length > 0}
                <span class="badge-count">{workspace.notifications.length}</span>
              {/if}
            </button>
            {#if notifOpen}
              <div class="notif-dropdown mwap-card stack" role="menu">
                <div class="row" style="justify-content:space-between;">
                  <strong>Client Activity</strong>
                  <button type="button" class="mwap-btn" onclick={() => (notifOpen = false)}>×</button>
                </div>
                {#if workspace.notifications.length === 0}
                  <p class="muted" style="margin:0;">No recent client messages or form checks.</p>
                {:else}
                  {#each workspace.notifications as n (n.id)}
                    <button type="button" class="notif-item" onclick={() => openNotification(n)}>
                      <div class="row" style="justify-content:space-between;">
                        <strong>{n.client_name}</strong>
                        <span class="pill">{n.kind === 'form_check' ? 'Form Check' : (n.channel || 'App').toUpperCase()}</span>
                      </div>
                      <span class="muted">{n.snippet || n.title}</span>
                    </button>
                  {/each}
                {/if}
              </div>
            {/if}
          </div>
        {/if}

        <a href="/settings" class="mwap-btn">Settings</a>

        {#if !workspace.isTrainer}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
            Call Trainer
          </button>
        {:else if workspace.selectedClient}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
            Call {workspace.selectedClient.display_name}
          </button>
        {/if}
      </div>
    </header>

    {#if workspace.callError}
      <p class="muted" role="alert">{workspace.callError}</p>
    {/if}

    <div class="workspace-grid" class:with-roster={workspace.isTrainer}>
      <main class="main-col">
        {@render children()}
      </main>

      {#if workspace.isTrainer}
        <aside class="roster-col mwap-card stack" aria-label="Trainer & Client Roster">
          <!-- Top pinned Trainer (Me) profile -->
          <button
            type="button"
            class="roster-card trainer-me"
            class:active={workspace.selectedClientId === null}
            onclick={() => workspace.selectClient(null)}
          >
            <div class="row" style="justify-content:space-between;">
              <strong>{workspace.me.display_name} (Me)</strong>
              <span class="pill">Trainer</span>
            </div>
            <span class="muted">All Messages · Programs · Schedule · Equipment · Workouts</span>
          </button>

          <div class="row" style="justify-content:space-between;margin-top:0.25rem;">
            <strong>My Clients ({workspace.myClients.length})</strong>
            <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => (showAddClient = !showAddClient)}>
              {showAddClient ? 'Cancel' : '+ Add Client'}
            </button>
          </div>

          {#if showAddClient}
            <form class="add-client-form stack" onsubmit={addClient}>
              <input class="mwap-input" required placeholder="Client full name" bind:value={newClientName} />
              <input type="email" class="mwap-input" placeholder="Client email (for login & reminders)" bind:value={newClientEmail} />
              <input type="tel" class="mwap-input" placeholder="Phone (for SMS reminders)" bind:value={newClientPhone} />
              <input class="mwap-input" placeholder="Goals (e.g. Strength & mobility)" bind:value={newClientGoals} />
              <select class="mwap-input" bind:value={newClientBadge}>
                <option value="On Track">On Track</option>
                <option value="Needs Check-In">Needs Check-In</option>
                <option value="Form Review">Form Review</option>
                <option value="Paused">Paused</option>
              </select>
              <input class="mwap-input" placeholder="Status note…" bind:value={newClientNote} />
              <button type="submit" class="mwap-btn mwap-btn-primary" disabled={addingClient}>
                {addingClient ? 'Adding…' : 'Create & Assign to Me'}
              </button>
            </form>
          {/if}

          {#if workspace.myClients.length === 0}
            <p class="muted" style="margin:0;">
              No clients yet. Click <strong>+ Add Client</strong> above to create and auto-assign your first client.
            </p>
          {:else}
            <div class="stack">
              {#each workspace.myClients as cli (cli.user_id)}
                <button
                  type="button"
                  class="roster-card"
                  class:active={workspace.selectedClientId === cli.user_id}
                  onclick={() => workspace.selectClient(cli.user_id)}
                >
                  <div class="row" style="justify-content:space-between;">
                    <strong>{cli.display_name}</strong>
                    <span class="pill">{cli.status_badge || 'On Track'}</span>
                  </div>
                  {#if cli.status_note}
                    <span class="muted">{cli.status_note}</span>
                  {/if}
                  <div class="row stats-mini">
                    <span>{cli.upcoming_sessions} sched</span>
                    <span>· {cli.equipment_count} equip</span>
                    {#if cli.pending_checks > 0}
                      <span class="alert-dot">· {cli.pending_checks} form</span>
                    {/if}
                    {#if !cli.is_owner}
                      <span>· Shared by {cli.trainer_name}</span>
                    {/if}
                  </div>
                </button>
              {/each}
            </div>
          {/if}

          {#if workspace.otherClients.length > 0}
            <div class="other-section stack">
              <strong class="muted">Other Trainers' Clients ({workspace.otherClients.length})</strong>
              {#each workspace.otherClients as ocli (ocli.user_id)}
                <div class="roster-card locked">
                  <div class="row" style="justify-content:space-between;">
                    <strong>{ocli.display_name}</strong>
                    <span class="pill">Locked</span>
                  </div>
                  <span class="muted">Managed by {ocli.trainer_name} (not shared)</span>
                </div>
              {/each}
            </div>
          {/if}

          <div class="roster-footer">
            <button type="button" class="mwap-btn" style="width:100%;" onclick={() => workspace.switchRole()}>
              Preview Client UI
            </button>
          </div>
        </aside>
      {/if}
    </div>
  </div>

  <VideoCallOverlay currentUserId={workspace.me.user_id} bind:activeCall={workspace.activeCall} />
{/if}

<style>
  .auth-center {
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1.5rem;
  }
  .auth-card {
    max-width: 440px;
    width: 100%;
    text-align: center;
  }
  .shell {
    max-width: 1380px;
    margin: 0 auto;
    padding: 1rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }
  .topbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .brand-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }
  .brand {
    font-size: 1.15rem;
    font-weight: 700;
    color: var(--text);
  }
  .scope-pill {
    border-color: var(--accent);
    color: var(--accent);
  }
  .nav-links {
    display: flex;
    flex-wrap: wrap;
    gap: 0.85rem;
    font-weight: 500;
  }
  .global-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }
  .notif-wrap {
    position: relative;
  }
  .badge-count {
    background: var(--accent);
    color: var(--accent-ink);
    border-radius: 999px;
    padding: 0.05rem 0.45rem;
    font-size: 0.75rem;
    font-weight: 700;
  }
  .notif-dropdown {
    position: absolute;
    right: 0;
    top: calc(100% + 0.45rem);
    width: min(360px, 90vw);
    z-index: 500;
    box-shadow: 0 10px 28px rgba(0, 0, 0, 0.2);
  }
  .notif-item {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    text-align: left;
    padding: 0.6rem 0.7rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }
  .notif-item:hover {
    border-color: var(--accent);
  }
  .workspace-grid {
    display: grid;
    grid-template-columns: 1fr;
    gap: 1rem;
    align-items: start;
  }
  .workspace-grid.with-roster {
    grid-template-columns: minmax(0, 1fr) 310px;
  }
  @media (max-width: 960px) {
    .workspace-grid.with-roster {
      grid-template-columns: 1fr;
    }
  }
  .roster-col {
    position: sticky;
    top: 1rem;
  }
  .roster-card {
    width: 100%;
    text-align: left;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    padding: 0.7rem 0.8rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }
  .roster-card:hover:not(.locked) {
    border-color: var(--accent);
  }
  .roster-card.active {
    border: 2px solid var(--accent);
    background: var(--surface);
  }
  .roster-card.trainer-me {
    background: var(--surface);
  }
  .roster-card.locked {
    opacity: 0.65;
    cursor: not-allowed;
  }
  .stats-mini {
    font-size: 0.78rem;
    color: var(--text-muted);
    gap: 0.3rem;
  }
  .alert-dot {
    color: var(--accent);
    font-weight: 600;
  }
  .add-client-form {
    padding: 0.65rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px dashed var(--accent);
  }
  .other-section {
    padding-top: 0.75rem;
    border-top: 1px solid var(--border-subtle);
  }
  .roster-footer {
    padding-top: 0.65rem;
    border-top: 1px solid var(--border-subtle);
  }
</style>
