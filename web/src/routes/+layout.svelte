<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import { page } from '$app/stores';
  import { apiFetch } from '$lib/mwap/api.js';
  import { createStreamHub } from '$lib/mwap/stream.js';
  import { themeStore } from '$lib/mwap/theme.svelte.js';
  import SignInCard from '$lib/mwap/components/SignInCard.svelte';
  import VideoCallOverlay from '$lib/mwap/components/VideoCallOverlay.svelte';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';

  let { children }: { children: Snippet } = $props();

  interface NavItem {
    href: string;
    label: string;
    requiresCapability?: string;
  }

  const allNavItems: NavItem[] = [
    { href: '/', label: 'Dashboard', requiresCapability: 'client.data' },
    { href: '/worklist', label: 'Work List', requiresCapability: 'trainer.tools' },
    { href: '/messages', label: 'Messages', requiresCapability: 'client.data' },
    { href: '/program', label: 'Program', requiresCapability: 'client.data' },
    { href: '/schedule', label: 'Schedule', requiresCapability: 'client.data' },
    { href: '/workouts', label: 'Workouts' },
    { href: '/equipment', label: 'Equipment' },
    { href: '/admin', label: 'Admin', requiresCapability: 'admin.panel' }
  ];

  const navItems = $derived(
    allNavItems.filter((item) => !item.requiresCapability || scopeStore.hasCapability(item.requiresCapability))
  );

  function roleLabel(role: string): string {
    switch (role) {
      case 'admin':
        return 'Administrator';
      case 'trainer':
        return 'Trainer';
      case 'support':
        return 'Support';
      default:
        return 'Client';
    }
  }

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

  // Mobile navigation drawer, mobile scope dropdown & profile control menu state
  let mobileNavOpen = $state(false);
  let mobileScopeOpen = $state(false);
  let profileMenuOpen = $state(false);

  const activeScopeLabel = $derived.by(() => {
    if (scopeStore.scope.kind === 'client' && scopeStore.selectedClient) {
      return scopeStore.selectedClient.display_name;
    }
    if (scopeStore.scope.kind === 'group' && scopeStore.selectedGroup) {
      return scopeStore.selectedGroup.name;
    }
    return 'All Clients';
  });

  function closeMenus() {
    mobileNavOpen = false;
    mobileScopeOpen = false;
    profileMenuOpen = false;
  }

  function toggleMobileNav() {
    mobileNavOpen = !mobileNavOpen;
    if (mobileNavOpen) {
      mobileScopeOpen = false;
      profileMenuOpen = false;
    }
  }

  function toggleMobileScope() {
    mobileScopeOpen = !mobileScopeOpen;
    if (mobileScopeOpen) {
      mobileNavOpen = false;
      profileMenuOpen = false;
    }
  }

  function toggleProfileMenu() {
    profileMenuOpen = !profileMenuOpen;
    if (profileMenuOpen) {
      mobileNavOpen = false;
      mobileScopeOpen = false;
    }
  }

  $effect(() => {
    // Close mobile drawers whenever route changes.
    void $page.url.pathname;
    mobileNavOpen = false;
    mobileScopeOpen = false;
    profileMenuOpen = false;
  });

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
        mobileScopeOpen = false;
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
    const cleanupTheme = themeStore.init();
    void scopeStore.refresh();
    const hub = createStreamHub();
    const unsub = hub.subscribe((ev) => {
      if (ev.type === 'chat.message' || ev.type === 'chat.draft') {
        void scopeStore.refresh();
      }
    });
    return () => {
      cleanupTheme();
      unsub();
      hub.close();
    };
  });
</script>

{#snippet scopeControls(closeOnSelect: boolean)}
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
      onclick={() => {
        scopeStore.selectAll();
        if (closeOnSelect) mobileScopeOpen = false;
      }}
    >
      <div class="row" style="justify-content:space-between;">
        <strong>{scopeStore.me?.display_name ?? ''}</strong>
        <span class="pill">All Clients</span>
      </div>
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
          <input type="email" class="mwap-input" placeholder="Email" bind:value={newClientEmail} />
          <input type="tel" class="mwap-input" placeholder="Phone" bind:value={newClientPhone} />
          <input class="mwap-input" placeholder="Preferred gym (optional)" bind:value={newClientGym} />
          <input class="mwap-input" placeholder="Goals (optional)" bind:value={newClientGoals} />
          <button type="submit" class="mwap-btn mwap-btn-primary compact-btn" disabled={addingClient}>
            {addingClient ? 'Saving…' : 'Pre-Add Client'}
          </button>
        </form>
      {/if}

      {#if scopeStore.myClients.length === 0}
        <p class="muted small-text" style="margin:0;">No clients</p>
      {:else}
        {#each scopeStore.myClients as cli (cli.user_id)}
          <button
            type="button"
            class="scope-item client-row"
            class:active={scopeStore.scope.kind === 'client' && scopeStore.scope.id === cli.user_id}
            onclick={() => {
              scopeStore.selectClient(cli.user_id);
              if (closeOnSelect) mobileScopeOpen = false;
            }}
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
      <p class="muted small-text" style="margin:0;">None</p>
    {:else}
      {#each scopeStore.manualGroups as grp (grp.id)}
        <div class="group-row-wrap">
          <button
            type="button"
            class="scope-item group-btn"
            class:active={scopeStore.scope.kind === 'group' && scopeStore.scope.id === grp.id}
            onclick={() => {
              scopeStore.selectGroup(grp);
              if (closeOnSelect) mobileScopeOpen = false;
            }}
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
      <strong class="section-title">Gym Groups</strong>
      {#if scopeStore.autoGymGroups.length === 0}
        <p class="muted small-text" style="margin:0;">None</p>
      {:else}
        {#each scopeStore.autoGymGroups as gym (gym.id)}
          <button
            type="button"
            class="scope-item"
            class:active={scopeStore.scope.kind === 'group' && scopeStore.scope.id === gym.id}
            onclick={() => {
              scopeStore.selectGroup(gym);
              if (closeOnSelect) mobileScopeOpen = false;
            }}
          >
            <div class="row" style="justify-content:space-between;">
              <strong>{gym.name}</strong>
              <span class="pill">{gym.client_ids.length}</span>
            </div>
          </button>
        {/each}
      {/if}
    </div>
  </section>
{/snippet}

{#if !scopeStore.loaded}
  <div class="auth-center">
    <p class="muted">Loading Fitness…</p>
  </div>
{:else if !scopeStore.authenticated || !scopeStore.me}
  <SignInCard
    appName="Fitness"
    logoSrc=""
    tagline="Sign in with your allowlisted Google account."
    nextPath={$page.url.pathname + $page.url.search}
    onDevSignedIn={() => void scopeStore.refresh()}
  />
{:else}
  <div class="shell">
    <header class="topbar mwap-card">
      <div class="topbar-main">
        <div class="topbar-left">
          <button
            type="button"
            class="mwap-btn mobile-menu-btn"
            aria-label={mobileNavOpen ? 'Close navigation menu' : 'Open navigation menu'}
            aria-expanded={mobileNavOpen}
            aria-controls="mobile-nav-drawer"
            onclick={toggleMobileNav}
          >
            {#if mobileScopeOpen && scopeStore.isTrainer}
        <div id="mobile-scope-drawer" class="mobile-scope-drawer stack" aria-label="Client and group selector">
          {@render scopeControls(true)}
        </div>
      {/if}

      {#if mobileNavOpen}
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
                <path d="M18 6L6 18M6 6l12 12" />
              </svg>
            {:else}
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
                <path d="M4 6h16M4 12h16M4 18h16" />
              </svg>
            {/if}
          </button>
          {#if scopeStore.isTrainer}
            <button
              type="button"
              class="mwap-btn mobile-scope-btn"
              class:mobile-scope-open={mobileScopeOpen}
              aria-label="Select client or group scope ({activeScopeLabel})"
              aria-expanded={mobileScopeOpen}
              aria-controls="mobile-scope-drawer"
              onclick={toggleMobileScope}
            >
              <span class="mobile-scope-label">{activeScopeLabel}</span>
              {#if scopeStore.unlinkedClients.length > 0}
                <span class="mobile-scope-badge" title="{scopeStore.unlinkedClients.length} unlinked client(s)">
                  {scopeStore.unlinkedClients.length}
                </span>
              {/if}
              <svg
                class="mobile-scope-chevron"
                class:rotated={mobileScopeOpen}
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2.2"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M6 9l6 6 6-6" />
              </svg>
            </button>
          {/if}
          <a href="/" class="brand" class:brand-hide-mobile-trainer={scopeStore.isTrainer} onclick={closeMenus}>Fitness</a>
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

        <div class="topbar-right">
          <div class="global-actions">
            {#if !scopeStore.isTrainer && !scopeStore.isSupport}
              <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
                Call Trainer
              </button>
            {:else if scopeStore.selectedClient}
              <button type="button" class="mwap-btn mwap-btn-primary" onclick={triggerVideoCall}>
                Call {scopeStore.selectedClient.display_name}
              </button>
            {/if}
          </div>

          <div class="profile-control">
            <button
              type="button"
              class="avatar-link"
              title="Profile & Account ({scopeStore.me.display_name})"
              aria-label="Open profile menu"
              aria-expanded={profileMenuOpen}
              aria-controls="topbar-profile-menu"
              onclick={toggleProfileMenu}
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
            </button>

            {#if profileMenuOpen}
              <div id="topbar-profile-menu" class="profile-menu mwap-card stack" role="menu">
                <div class="stack" style="gap:0.15rem;">
                  <strong>{scopeStore.me.display_name}</strong>
                  <span class="muted small-text">{roleLabel(scopeStore.role)}</span>
                </div>
                {#if scopeStore.isAdmin}
                  <a href="/admin" class="mwap-btn" role="menuitem" onclick={closeMenus}>
                    Admin Console
                  </a>
                {/if}
                <a href="/account" class="mwap-btn" role="menuitem" onclick={closeMenus}>
                  Account &amp; Notifications
                  {#if scopeStore.unreadNotificationsCount > 0}
                    <span class="pill">{scopeStore.unreadNotificationsCount}</span>
                  {/if}
                </a>
                {#if scopeStore.canPreviewRoles}
                  <button
                    type="button"
                    class="mwap-btn"
                    role="menuitem"
                    onclick={() => {
                      closeMenus();
                      void scopeStore.switchRole();
                    }}
                  >
                    {scopeStore.isTrainer ? 'Preview Client UI' : 'Exit Client Preview'}
                  </button>
                {/if}
              </div>
            {/if}
          </div>
        </div>
      </div>

      {#if mobileScopeOpen && scopeStore.isTrainer}
        <div id="mobile-scope-drawer" class="mobile-scope-drawer stack" aria-label="Client and group selector">
          {@render scopeControls(true)}
        </div>
      {/if}

      {#if mobileNavOpen}
        <nav id="mobile-nav-drawer" class="mobile-nav-drawer stack" aria-label="Mobile navigation">
          <div class="mobile-nav-links">
            {#each navItems as item (item.href)}
              <a
                href={item.href}
                class="nav-item"
                class:active={isNavActive(item.href, $page.url.pathname)}
                onclick={closeMenus}
              >
                {item.label}
              </a>
            {/each}
          </div>
          {#if (!scopeStore.isTrainer && !scopeStore.isSupport) || scopeStore.selectedClient}
            <div class="row" style="justify-content:flex-end;">
              {#if !scopeStore.isTrainer && !scopeStore.isSupport}
                <button
                  type="button"
                  class="mwap-btn mwap-btn-primary compact-btn"
                  onclick={() => {
                    closeMenus();
                    void triggerVideoCall();
                  }}
                >
                  Call Trainer
                </button>
              {:else if scopeStore.selectedClient}
                <button
                  type="button"
                  class="mwap-btn mwap-btn-primary compact-btn"
                  onclick={() => {
                    closeMenus();
                    void triggerVideoCall();
                  }}
                >
                  Call {scopeStore.selectedClient.display_name}
                </button>
              {/if}
            </div>
          {/if}
        </nav>
      {/if}
    </header>

    {#if scopeStore.callError}
      <p class="muted" role="alert">{scopeStore.callError}</p>
    {/if}

    <div class="workspace-grid" class:with-left-profile={scopeStore.isTrainer}>
      {#if scopeStore.isTrainer}
        <aside class="profile-col mwap-card stack" aria-label="Trainer Profile Column">
          {@render scopeControls(false)}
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
  .shell {
    width: 100%;
    max-width: 1440px;
    margin: 0 auto;
    padding: 1rem;
    box-sizing: border-box;
    overflow-x: clip;
    display: flex;
    flex-direction: column;
    gap: 1rem;
  }
  .topbar {
    width: 100%;
    max-width: 100%;
    box-sizing: border-box;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }
  .topbar-main {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    width: 100%;
  }
  .topbar-left {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    min-width: 0;
  }
  .topbar-right {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    margin-left: auto;
  }
  .mobile-menu-btn {
    display: none;
    width: 42px;
    height: 42px;
    min-height: 42px;
    padding: 0;
    flex-shrink: 0;
  }
  .mobile-scope-btn {
    display: none;
    align-items: center;
    gap: 0.4rem;
    min-height: 40px;
    max-width: 100%;
    min-width: 0;
    padding: 0.35rem 0.65rem;
    font-weight: 600;
    font-size: 0.9rem;
    border-color: var(--border);
  }
  .mobile-scope-btn.mobile-scope-open {
    border-color: var(--accent);
  }
  .mobile-scope-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .mobile-scope-badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 999px;
    background: var(--danger);
    color: #ffffff;
    font-size: 0.7rem;
    font-weight: 700;
    flex-shrink: 0;
  }
  .mobile-scope-chevron {
    flex-shrink: 0;
    transition: transform 0.15s ease;
  }
  .mobile-scope-chevron.rotated {
    transform: rotate(180deg);
  }
  .mobile-scope-drawer {
    display: none;
    padding-top: 0.65rem;
    border-top: 1px solid var(--border-subtle);
    max-height: min(72vh, 520px);
    overflow-y: auto;
    overscroll-behavior: contain;
    gap: 0.75rem;
  }
  .profile-control {
    position: relative;
    display: flex;
    align-items: center;
    flex-shrink: 0;
  }
  .profile-menu {
    position: absolute;
    top: calc(100% + 0.5rem);
    right: 0;
    min-width: 220px;
    z-index: 40;
    gap: 0.5rem;
    padding: 0.8rem;
  }
  .avatar-link {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 42px;
    height: 42px;
    padding: 0;
    border-radius: 999px;
    border: 2px solid var(--accent);
    background: var(--surface-2);
    color: var(--text);
    text-decoration: none;
    cursor: pointer;
    flex-shrink: 0;
  }
  .mobile-nav-drawer {
    padding-top: 0.65rem;
    border-top: 1px solid var(--border-subtle);
    gap: 0.65rem;
  }
  .mobile-nav-links {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.4rem;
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
  .workspace-grid {
    display: grid;
    grid-template-columns: 1fr;
    gap: 1rem;
    align-items: start;
  }
  .workspace-grid.with-left-profile {
    grid-template-columns: 295px minmax(0, 1fr);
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
  @media (max-width: 960px) {
    .workspace-grid.with-left-profile {
      grid-template-columns: 1fr;
    }
    .profile-col {
      position: static;
    }
  }
  @media (max-width: 768px) {
    .shell {
      width: 100%;
      max-width: 100%;
      padding: 0.65rem;
      box-sizing: border-box;
      overflow-x: clip;
    }
    .topbar {
      width: 100%;
      max-width: 100%;
      padding: 0.65rem 0.8rem;
      box-sizing: border-box;
    }
    .topbar-main {
      flex-wrap: nowrap;
      justify-content: space-between;
      width: 100%;
    }
    .mobile-menu-btn {
      display: inline-flex;
    }
    .mobile-scope-btn {
      display: inline-flex;
    }
    .mobile-scope-drawer {
      display: flex;
    }
    .brand-hide-mobile-trainer {
      display: none;
    }
    .profile-col {
      display: none;
    }
    .nav-links,
    .global-actions {
      display: none;
    }
    .topbar-left {
      flex: 1;
      min-width: 0;
    }
    .topbar-right {
      margin-left: 0;
      flex-shrink: 0;
    }
  }
</style>
