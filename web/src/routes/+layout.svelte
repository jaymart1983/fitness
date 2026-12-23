<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import { page } from '$app/stores';
  import { apiFetch } from '$lib/mwap/api.js';
  import { createStreamHub } from '$lib/mwap/stream.js';
  import VideoCallOverlay from '$lib/mwap/components/VideoCallOverlay.svelte';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';

  let { children }: { children: Snippet } = $props();

  const navItems = [
    { href: '/', label: 'Dashboard' },
    { href: '/messages', label: 'Messages' },
    { href: '/program', label: 'Program' },
    { href: '/schedule', label: 'Schedule' },
    { href: '/workouts', label: 'Workouts' },
    { href: '/equipment', label: 'Equipment' }
  ];

  // Trainer: Invite / Pre-Add Client form
  let showAddClient = $state(false);
  let newClientName = $state('');
  let newClientEmail = $state('');
  let newClientPhone = $state('');
  let newClientGym = $state('');
  let newClientGoals = $state('');
  let addingClient = $state(false);

  // Trainer: New Manual Group form
  let showNewGroup = $state(false);
  let newGroupName = $state('');
  let newGroupDesc = $state('');
  let newGroupClientIds = $state<string[]>([]);
  let creatingGroup = $state(false);

  let claimingId = $state('');

  function initials(name: string): string {
    const parts = (name || 'U').trim().split(/\s+/);
    return parts
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase() ?? '')
      .join('');
  }

  function isNavActive(href: string, pathname: string): boolean {
    if (href === '/') return pathname === '/';
    return pathname === href || pathname.startsWith(href + '/');
  }

  async function inviteClient(e: SubmitEvent) {
    e.preventDefault();
    if ((!newClientName.trim() && !newClientEmail.trim() && !newClientPhone.trim()) || addingClient) return;
    addingClient = true;
    try {
      const res = await apiFetch<{ client: { user_id: string } }>('/api/fitness/clients/invite', {
        method: 'POST',
        body: JSON.stringify({
          display_name: newClientName.trim(),
          email: newClientEmail.trim(),
          phone_number: newClientPhone.trim(),
          preferred_gym_name: newClientGym.trim(),
          goals: newClientGoals.trim()
        })
      });
      newClientName = '';
      newClientEmail = '';
      newClientPhone = '';
      newClientGym = '';
      newClientGoals = '';
      showAddClient = false;
      await scopeStore.refresh();
      if (res.client?.user_id) {
        scopeStore.selectClient(res.client.user_id);
      }
    } finally {
      addingClient = false;
    }
  }

  async function handleClaim(clientId: string) {
    claimingId = clientId;
    try {
      await scopeStore.claimClient(clientId);
    } finally {
      claimingId = '';
    }
  }

  function toggleGroupMember(clientId: string) {
    if (newGroupClientIds.includes(clientId)) {
      newGroupClientIds = newGroupClientIds.filter((id) => id !== clientId);
    } else {
      newGroupClientIds = [...newGroupClientIds, clientId];
    }
  }

  async function handleCreateGroup(e: SubmitEvent) {
    e.preventDefault();
    if (!newGroupName.trim() || creatingGroup) return;
    creatingGroup = true;
    try {
      await scopeStore.createGroup(newGroupName.trim(), newGroupDesc.trim(), newGroupClientIds);
      newGroupName = '';
      newGroupDesc = '';
      newGroupClientIds = [];
      showNewGroup = false;
    } finally {
      creatingGroup = false;
    }
  }

  async function triggerVideoCall() {
    if (!scopeStore.me) return;
    if (scopeStore.isTrainer) {
      const target = scopeStore.selectedClient;
      if (!target) return;
      await scopeStore.startCall(target.user_id, target.display_name, `Coaching Session with ${target.display_name}`);
    } else {
      await scopeStore.startCall(
        scopeStore.me.trainer_id || 'trainer-default',
        'Trainer',
        'Live Form / Equipment Check'
      );
    }
  }

  $effect(() => {
    void scopeStore.refresh();
    const hub = createStreamHub();
    const unsub = hub.subscribe((ev) => {
      if (ev.type === 'chat.message' || ev.type === 'chat.draft') {
        void scopeStore.refresh();
      }
    });
    return () => {
      unsub();
      hub.close();
    };
  });
</script>

{#if !scopeStore.loaded}
  <div class="auth-center">
    <p class="muted">Loading Fitness…</p>
  </div>
{:else if !scopeStore.authenticated || !scopeStore.me}
  <div class="auth-center">
    <section class="mwap-card auth-card stack">
      <h1 style="margin:0;">Fitness</h1>
      <p class="muted" style="margin:0;">
        Sign in with Google to access your coaching studio, workout library, AI equipment profile,
        omnichannel messaging, and live video sessions.
      </p>
      <a href="/auth/google/start" class="mwap-btn mwap-btn-primary">Sign in with Google</a>
    </section>
  </div>
{:else}
  <div class="shell">
    <header class="topbar mwap-card">
      <div class="left-brand">
        <a
          href="/account"
          class="avatar-link"
          title="Account & Notifications ({scopeStore.me.display_name})"
          aria-label="Account and Notifications"
        >
          {#if scopeStore.me.avatar_asset_id}
            <img
              src="/api/media/{encodeURIComponent(scopeStore.me.avatar_asset_id)}"
              alt={scopeStore.me.display_name}
              class="avatar-img"
            />
          {:else}
            <span class="avatar-initials">{initials(scopeStore.me.display_name)}</span>
          {/if}
          {#if scopeStore.unreadNotificationsCount > 0}
            <span class="avatar-badge" aria-label="{scopeStore.unreadNotificationsCount} notifications">
              {scopeStore.unreadNotificationsCount > 99 ? '99+' : scopeStore.unreadNotificationsCount}
            </span>
          {/if}
        </a>
        <a href="/" class="brand">Fitness</a>
      </div>

      <nav class="nav-links" aria-label="Main navigation">
        {#each navItems as item (item.href)}
          <a
            href={item.href}
            class="nav-item"
            class:active={isNavActive(item.href, $page.url.pathname)}
          >
            {item.label}
          </a>
        {/each}
      </nav>

      <div class="global-actions">
        {#if scopeStore.isTrainer}
          <span class="pill scope-pill">{scopeStore.scope.label}</span>
        {:else}
          <span class="pill">Client</span>
        {/if}

        {#if !scopeStore.isTrainer}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
            Call Trainer
          </button>
        {:else if scopeStore.selectedClient}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
            Call {scopeStore.selectedClient.display_name}
          </button>
        {/if}
      </div>
    </header>

    {#if scopeStore.callError}
      <p class="muted" role="alert">{scopeStore.callError}</p>
    {/if}

    <div class="workspace-grid" class:with-left-profile={scopeStore.isTrainer}>
      {#if scopeStore.isTrainer}
        <aside class="profile-col mwap-card stack" aria-label="Trainer Profile Column">
          <!-- 1. Unlinked Clients (Top, above Trainer's name) -->
          {#if scopeStore.unlinkedClients.length > 0}
            <section class="col-section stack">
              <div class="row" style="justify-content:space-between;">
                <strong class="section-title">Unlinked Clients ({scopeStore.unlinkedClients.length})</strong>
                <span class="pill warn-pill">Needs Trainer</span>
              </div>
              {#each scopeStore.unlinkedClients as ucli (ucli.user_id)}
                <div class="unlinked-card">
                  <div class="row" style="justify-content:space-between;align-items:center;">
                    <div class="stack" style="gap:0.1rem;">
                      <strong>{ucli.display_name}</strong>
                      {#if ucli.email}
                        <span class="muted small-text">{ucli.email}</span>
                      {/if}
                    </div>
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary compact-btn"
                      disabled={claimingId === ucli.user_id}
                      onclick={() => handleClaim(ucli.user_id)}
                    >
                      {claimingId === ucli.user_id ? 'Claiming…' : 'Claim'}
                    </button>
                  </div>
                </div>
              {/each}
            </section>
          {/if}

          <!-- 2. Trainer's Own Name (Aggregate ALL scope) -->
          <section class="col-section stack">
            <button
              type="button"
              class="scope-item trainer-root"
              class:active={scopeStore.scope.kind === 'all'}
              onclick={() => scopeStore.selectAll()}
            >
              <div class="row" style="justify-content:space-between;">
                <strong>{scopeStore.me.display_name}</strong>
                <span class="pill">All Clients</span>
              </div>
              <span class="muted small-text">Aggregate view across all assigned clients</span>
            </button>

            <!-- 3. Assigned Clients (slightly indented below Trainer's name) -->
            <div class="clients-indent stack">
              <div class="row" style="justify-content:space-between;">
                <span class="muted small-text"><strong>Clients ({scopeStore.myClients.length})</strong></span>
                <button
                  type="button"
                  class="mwap-btn compact-btn"
                  onclick={() => (showAddClient = !showAddClient)}
                >
                  {showAddClient ? 'Cancel' : '+ Invite'}
                </button>
              </div>

              {#if showAddClient}
                <form class="inline-form stack" onsubmit={inviteClient}>
                  <input class="mwap-input" placeholder="Client name" bind:value={newClientName} />
                  <input type="email" class="mwap-input" placeholder="Email (auto-assigns on login)" bind:value={newClientEmail} />
                  <input type="tel" class="mwap-input" placeholder="Phone (auto-assigns on login)" bind:value={newClientPhone} />
                  <input class="mwap-input" placeholder="Preferred gym (optional)" bind:value={newClientGym} />
                  <input class="mwap-input" placeholder="Goals (optional)" bind:value={newClientGoals} />
                  <button type="submit" class="mwap-btn mwap-btn-primary compact-btn" disabled={addingClient}>
                    {addingClient ? 'Saving…' : 'Pre-Add Client'}
                  </button>
                </form>
              {/if}

              {#if scopeStore.myClients.length === 0}
                <p class="muted small-text" style="margin:0;">
                  No assigned clients yet. Pre-add by email/phone or claim an unlinked client above.
                </p>
              {:else}
                {#each scopeStore.myClients as cli (cli.user_id)}
                  <button
                    type="button"
                    class="scope-item client-row"
                    class:active={scopeStore.scope.kind === 'client' && scopeStore.scope.id === cli.user_id}
                    onclick={() => scopeStore.selectClient(cli.user_id)}
                  >
                    <div class="row" style="justify-content:space-between;">
                      <strong>{cli.display_name}</strong>
                      <span class="pill">{cli.status_badge || 'On Track'}</span>
                    </div>
                    <div class="row stats-mini">
                      <span>{cli.upcoming_sessions} sched</span>
                      <span>· {cli.equipment_count} equip</span>
                      {#if cli.pending_checks > 0}
                        <span class="alert-dot">· {cli.pending_checks} form</span>
                      {/if}
                    </div>
                  </button>
                {/each}
              {/if}
            </div>
          </section>

          <!-- 4. Groups (Bottom of Profile Column: Manual Groups on top, Auto Gym Groups at bottom) -->
          <section class="col-section groups-section stack">
            <div class="row" style="justify-content:space-between;">
              <strong class="section-title">Manual Groups</strong>
              <button
                type="button"
                class="mwap-btn compact-btn"
                onclick={() => (showNewGroup = !showNewGroup)}
              >
                {showNewGroup ? 'Cancel' : '+ New Group'}
              </button>
            </div>

            {#if showNewGroup}
              <form class="inline-form stack" onsubmit={handleCreateGroup}>
                <input class="mwap-input" required placeholder="Group name" bind:value={newGroupName} />
                <input class="mwap-input" placeholder="Description (optional)" bind:value={newGroupDesc} />
                {#if scopeStore.myClients.length > 0}
                  <div class="member-checklist">
                    {#each scopeStore.myClients as cli (cli.user_id)}
                      <label class="check-row">
                        <input
                          type="checkbox"
                          checked={newGroupClientIds.includes(cli.user_id)}
                          onchange={() => toggleGroupMember(cli.user_id)}
                        />
                        <span>{cli.display_name}</span>
                      </label>
                    {/each}
                  </div>
                {/if}
                <button type="submit" class="mwap-btn mwap-btn-primary compact-btn" disabled={creatingGroup}>
                  {creatingGroup ? 'Creating…' : 'Create Group'}
                </button>
              </form>
            {/if}

            {#if scopeStore.manualGroups.length === 0}
              <p class="muted small-text" style="margin:0;">No manual groups yet.</p>
            {:else}
              {#each scopeStore.manualGroups as grp (grp.id)}
                <div class="group-row-wrap">
                  <button
                    type="button"
                    class="scope-item group-btn"
                    class:active={scopeStore.scope.kind === 'group' && scopeStore.scope.id === grp.id}
                    onclick={() => scopeStore.selectGroup(grp)}
                  >
                    <div class="row" style="justify-content:space-between;">
                      <strong>{grp.name}</strong>
                      <span class="pill">{grp.client_ids.length}</span>
                    </div>
                  </button>
                  <button
                    type="button"
                    class="mwap-btn icon-del-btn"
                    title="Delete group"
                    aria-label="Delete group {grp.name}"
                    onclick={() => scopeStore.deleteGroup(grp.id)}
                  >
                    ×
                  </button>
                </div>
              {/each}
            {/if}

            <div class="gym-groups-sub stack">
              <strong class="section-title">Automatic Gym Groups</strong>
              {#if scopeStore.autoGymGroups.length === 0}
                <p class="muted small-text" style="margin:0;">
                  Auto-grouped when clients save a Preferred Gym in Account.
                </p>
              {:else}
                {#each scopeStore.autoGymGroups as gym (gym.id)}
                  <button
                    type="button"
                    class="scope-item"
                    class:active={scopeStore.scope.kind === 'group' && scopeStore.scope.id === gym.id}
                    onclick={() => scopeStore.selectGroup(gym)}
                  >
                    <div class="row" style="justify-content:space-between;">
                      <strong>{gym.name}</strong>
                      <span class="pill">{gym.client_ids.length}</span>
                    </div>
                    <span class="muted small-text">Auto gym group</span>
                  </button>
                {/each}
              {/if}
            </div>
          </section>

          <div class="col-footer">
            <button type="button" class="mwap-btn" style="width:100%;" onclick={() => scopeStore.switchRole()}>
              Preview Client UI
            </button>
          </div>
        </aside>
      {/if}

      <main class="main-col">
        {@render children()}
      </main>
    </div>
  </div>

  <VideoCallOverlay currentUserId={scopeStore.me.user_id} bind:activeCall={scopeStore.activeCall} />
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
    max-width: 1440px;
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
  .left-brand {
    display: flex;
    align-items: center;
    gap: 0.7rem;
  }
  .avatar-link {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 42px;
    height: 42px;
    border-radius: 999px;
    border: 2px solid var(--accent);
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
    flex-shrink: 0;
  }
  .avatar-link:hover {
    text-decoration: none;
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 25%, transparent);
  }
  .avatar-img {
    width: 100%;
    height: 100%;
    border-radius: 999px;
    object-fit: cover;
  }
  .avatar-initials {
    font-size: 0.9rem;
    font-weight: 700;
  }
  .avatar-badge {
    position: absolute;
    top: -5px;
    right: -6px;
    min-width: 19px;
    height: 19px;
    padding: 0 4px;
    border-radius: 999px;
    background: var(--danger);
    color: #ffffff;
    font-size: 0.7rem;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 2px solid var(--surface);
  }
  .brand {
    font-size: 1.15rem;
    font-weight: 700;
    color: var(--text);
  }
  .nav-links {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
    font-weight: 500;
  }
  .nav-item {
    padding: 0.4rem 0.75rem;
    border-radius: var(--r-md);
    color: var(--text);
    text-decoration: none;
  }
  .nav-item:hover {
    background: var(--surface-2);
    text-decoration: none;
  }
  .nav-item.active {
    background: var(--accent);
    color: var(--accent-ink);
  }
  .global-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }
  .scope-pill {
    border-color: var(--accent);
    color: var(--accent);
  }
  .workspace-grid {
    display: grid;
    grid-template-columns: 1fr;
    gap: 1rem;
    align-items: start;
  }
  .workspace-grid.with-left-profile {
    grid-template-columns: 295px minmax(0, 1fr);
  }
  @media (max-width: 960px) {
    .workspace-grid.with-left-profile {
      grid-template-columns: 1fr;
    }
  }
  .profile-col {
    position: sticky;
    top: 1rem;
  }
  .col-section {
    gap: 0.55rem;
  }
  .section-title {
    font-size: 0.82rem;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-muted);
  }
  .warn-pill {
    border-color: var(--danger);
    color: var(--danger);
  }
  .unlinked-card {
    padding: 0.6rem 0.7rem;
    border-radius: var(--r-md);
    border: 1px dashed var(--danger);
    background: var(--surface-2);
  }
  .scope-item {
    width: 100%;
    text-align: left;
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    padding: 0.6rem 0.75rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }
  .scope-item:hover {
    border-color: var(--accent);
  }
  .scope-item.active {
    border: 2px solid var(--accent);
    background: var(--surface);
  }
  .trainer-root {
    background: var(--surface);
  }
  .clients-indent {
    margin-left: 0.75rem;
    padding-left: 0.65rem;
    border-left: 2px solid var(--border-subtle);
    gap: 0.5rem;
  }
  .groups-section {
    padding-top: 0.75rem;
    border-top: 1px solid var(--border-subtle);
  }
  .gym-groups-sub {
    padding-top: 0.5rem;
    gap: 0.45rem;
  }
  .group-row-wrap {
    display: flex;
    gap: 0.35rem;
    align-items: stretch;
  }
  .group-btn {
    flex: 1;
  }
  .icon-del-btn {
    min-height: 32px;
    padding: 0.2rem 0.55rem;
  }
  .compact-btn {
    min-height: 30px;
    padding: 0.25rem 0.6rem;
    font-size: 0.8rem;
  }
  .inline-form {
    padding: 0.6rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px dashed var(--accent);
    gap: 0.45rem;
  }
  .member-checklist {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    max-height: 130px;
    overflow-y: auto;
  }
  .check-row {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    font-size: 0.85rem;
  }
  .stats-mini {
    font-size: 0.76rem;
    color: var(--text-muted);
    gap: 0.25rem;
  }
  .small-text {
    font-size: 0.8rem;
  }
  .alert-dot {
    color: var(--accent);
    font-weight: 600;
  }
  .col-footer {
    padding-top: 0.65rem;
    border-top: 1px solid var(--border-subtle);
  }
</style>
