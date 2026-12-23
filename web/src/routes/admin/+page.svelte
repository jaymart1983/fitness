<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore, type FitnessRole } from '$lib/fitness/scope.svelte.js';

  interface AdminTrainerSummary {
    user_id: string;
    display_name: string;
    email: string;
    phone_number?: string;
    role: FitnessRole;
    status_badge: string;
    client_count: number;
    pre_provisioned: boolean;
    updated_at: string;
  }

  interface AdminClientSummary {
    user_id: string;
    display_name: string;
    email: string;
    phone_number?: string;
    preferred_gym_name?: string;
    status_badge: string;
    unlinked: boolean;
    trainer_id?: string;
    trainer_name?: string;
    shared_with_trainer_ids?: string[];
    pre_provisioned: boolean;
    updated_at: string;
  }

  let loading = $state(false);
  let statusBanner = $state('');
  let errorBanner = $state('');

  let admins = $state<AdminTrainerSummary[]>([]);
  let trainers = $state<AdminTrainerSummary[]>([]);
  let clients = $state<AdminClientSummary[]>([]);
  let supportUsers = $state<AdminTrainerSummary[]>([]);
  let roleMatrix = $state<Record<string, string[]>>({});

  // Provision / Setup Account form (Trainer, Client, Support, Admin)
  let newRole = $state<FitnessRole>('trainer');
  let newName = $state('');
  let newEmail = $state('');
  let newPhone = $state('');
  let newTrainerId = $state('');
  let newGym = $state('');
  let newGoals = $state('');
  let creating = $state(false);

  // Per-client trainer reassignment selections
  let assignDrafts = $state<Record<string, string>>({});
  let updatingId = $state('');

  const assignableCoaches = $derived([...admins, ...trainers]);

  async function loadAdminOverview() {
    if (!scopeStore.authenticated || !scopeStore.isAdmin) return;
    loading = true;
    errorBanner = '';
    try {
      const res = await apiFetch<{
        admins: AdminTrainerSummary[];
        trainers: AdminTrainerSummary[];
        clients: AdminClientSummary[];
        support_users: AdminTrainerSummary[];
        role_matrix: Record<string, string[]>;
      }>('/api/fitness/admin/overview');
      admins = res.admins ?? [];
      trainers = res.trainers ?? [];
      clients = res.clients ?? [];
      supportUsers = res.support_users ?? [];
      roleMatrix = res.role_matrix ?? {};

      const nextDrafts: Record<string, string> = {};
      for (const c of clients) {
        nextDrafts[c.user_id] = c.trainer_id || '';
      }
      assignDrafts = nextDrafts;
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Unable to load admin console';
    } finally {
      loading = false;
    }
  }

  async function createAccount(e: SubmitEvent) {
    e.preventDefault();
    if ((!newName.trim() && !newEmail.trim()) || creating) return;
    creating = true;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch('/api/fitness/admin/accounts', {
        method: 'POST',
        body: JSON.stringify({
          display_name: newName.trim(),
          email: newEmail.trim(),
          phone_number: newPhone.trim(),
          role: newRole,
          trainer_id: newRole === 'client' ? newTrainerId : '',
          preferred_gym_name: newRole === 'client' ? newGym.trim() : '',
          goals: newRole === 'client' ? newGoals.trim() : ''
        })
      });
      statusBanner = `Provisioned ${newRole} account for "${newName.trim() || newEmail.trim()}". They will receive this role automatically on sign-in.`;
      newName = '';
      newEmail = '';
      newPhone = '';
      newGym = '';
      newGoals = '';
      await Promise.all([loadAdminOverview(), scopeStore.refresh()]);
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to create account';
    } finally {
      creating = false;
    }
  }

  async function saveClientAssignment(client: AdminClientSummary) {
    updatingId = client.user_id;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(`/api/fitness/admin/accounts/${encodeURIComponent(client.user_id)}`, {
        method: 'PATCH',
        body: JSON.stringify({
          trainer_id: assignDrafts[client.user_id] ?? ''
        })
      });
      statusBanner = `Updated trainer assignment for ${client.display_name}.`;
      await Promise.all([loadAdminOverview(), scopeStore.refresh()]);
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to update client assignment';
    } finally {
      updatingId = '';
    }
  }

  async function changeAccountRole(userId: string, displayName: string, role: FitnessRole) {
    updatingId = userId;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(`/api/fitness/admin/accounts/${encodeURIComponent(userId)}`, {
        method: 'PATCH',
        body: JSON.stringify({ role })
      });
      statusBanner = `Updated role for ${displayName} to ${role}.`;
      await Promise.all([loadAdminOverview(), scopeStore.refresh()]);
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to update account role';
    } finally {
      updatingId = '';
    }
  }

  $effect(() => {
    if (scopeStore.authenticated && scopeStore.isAdmin) {
      void loadAdminOverview();
    }
  });
</script>

{#if !scopeStore.isAdmin}
  <section class="mwap-card stack">
    <h1 style="margin:0;">Administrator Access Required</h1>
    <p class="muted" style="margin:0;">
      This section is restricted to Fitness Administrators.
    </p>
    <div>
      <a href="/" class="mwap-btn">Back to Dashboard</a>
    </div>
  </section>
{:else}
  <div class="stack">
    <section class="mwap-card row" style="justify-content:space-between;">
      <div>
        <div class="row">
          <h1 style="margin:0;">Admin Console</h1>
          <span class="pill pill-admin">Administrator</span>
        </div>
        <p class="muted" style="margin:0.2rem 0 0;">
          View trainer and client directories, assign clients to trainers, and provision Trainer or Client accounts for onboarding and testing.
        </p>
      </div>
      <div class="row">
        <span class="pill">{trainers.length} Trainers</span>
        <span class="pill">{clients.length} Clients</span>
        <span class="pill">{admins.length} Admins</span>
      </div>
    </section>

    {#if statusBanner}
      <div class="mwap-card banner-ok" role="status" aria-live="polite">{statusBanner}</div>
    {/if}
    {#if errorBanner}
      <div class="mwap-card banner-err" role="alert">{errorBanner}</div>
    {/if}

    <!-- Provision Trainer / Client / Support Account -->
    <section class="mwap-card stack">
      <div>
        <h2 style="margin:0;">Set Up Trainer or Client Account</h2>
        <p class="muted" style="margin:0.2rem 0 0;">
          Pre-provision an account by email (remember to include the email in <code>FITNESS_AUTH_ALLOWED_EMAILS</code> if sign-in allowlisting is enabled). When that user signs in with Google, their role and trainer assignment link automatically.
        </p>
      </div>

      <form class="stack" onsubmit={createAccount}>
        <div class="grid-3">
          <label class="field">
            <span>Account Role</span>
            <select class="mwap-input" bind:value={newRole}>
              <option value="trainer">Trainer</option>
              <option value="client">Client</option>
              <option value="support">Support (Workouts &amp; Equipment Library Only)</option>
              <option value="admin">Administrator</option>
            </select>
          </label>
          <label class="field">
            <span>Display Name</span>
            <input class="mwap-input" required placeholder="e.g., Coach Jordan or Taylor Client" bind:value={newName} />
          </label>
          <label class="field">
            <span>Email Address</span>
            <input type="email" class="mwap-input" required placeholder="person@example.com" bind:value={newEmail} />
          </label>
        </div>

        <div class="grid-3">
          <label class="field">
            <span>Phone Number (optional)</span>
            <input type="tel" class="mwap-input" placeholder="+1 555-0100" bind:value={newPhone} />
          </label>
          {#if newRole === 'client'}
            <label class="field">
              <span>Assign to Trainer</span>
              <select class="mwap-input" bind:value={newTrainerId}>
                <option value="">Unlinked (client can be claimed later)</option>
                {#each assignableCoaches as coach (coach.user_id)}
                  <option value={coach.user_id}>{coach.display_name} ({coach.role})</option>
                {/each}
              </select>
            </label>
            <label class="field">
              <span>Preferred Gym (optional)</span>
              <input class="mwap-input" placeholder="e.g., Downtown Fitness" bind:value={newGym} />
            </label>
          {/if}
        </div>

        {#if newRole === 'client'}
          <label class="field">
            <span>Client Goals (optional)</span>
            <input class="mwap-input" placeholder="e.g., Strength & mobility 3x/week" bind:value={newGoals} />
          </label>
        {/if}

        <div class="row">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={creating}>
            {creating ? 'Creating…' : `Create ${newRole.charAt(0).toUpperCase() + newRole.slice(1)} Account`}
          </button>
        </div>
      </form>
    </section>

    <!-- Trainers & Administrators Directory -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Trainers &amp; Administrators</h2>
        {#if loading}<span class="muted">Refreshing…</span>{/if}
      </div>

      {#if assignableCoaches.length === 0}
        <p class="muted" style="margin:0;">No trainers or administrators found yet.</p>
      {:else}
        <div class="stack" style="gap:0.6rem;">
          {#each assignableCoaches as coach (coach.user_id)}
            <div class="dir-row">
              <div>
                <div class="row">
                  <strong>{coach.display_name}</strong>
                  <span class="pill" class:pill-admin={coach.role === 'admin'}>{coach.role}</span>
                  {#if coach.pre_provisioned}
                    <span class="pill">Awaiting first login</span>
                  {/if}
                </div>
                <div class="muted">
                  {coach.email || 'No email'}
                  {#if coach.phone_number} · {coach.phone_number}{/if}
                  · {coach.client_count} assigned client{coach.client_count === 1 ? '' : 's'}
                </div>
              </div>
              <div class="row">
                {#if coach.user_id !== scopeStore.me?.user_id}
                  <select
                    class="mwap-input compact-select"
                    aria-label="Role for {coach.display_name}"
                    value={coach.role}
                    disabled={updatingId === coach.user_id}
                    onchange={(e) =>
                      changeAccountRole(
                        coach.user_id,
                        coach.display_name,
                        (e.currentTarget as HTMLSelectElement).value as FitnessRole
                      )}
                  >
                    <option value="admin">Admin</option>
                    <option value="trainer">Trainer</option>
                    <option value="client">Client</option>
                    <option value="support">Support</option>
                  </select>
                {:else}
                  <span class="muted">You</span>
                {/if}
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <!-- Clients Directory (Separated From Admin's Own Profile) -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <div>
          <h2 style="margin:0;">Client Profiles &amp; Assignments ({clients.length})</h2>
          <p class="muted" style="margin:0.2rem 0 0;">
            Overview of all client names and trainer assignments, kept separate from your personal coaching profile.
          </p>
        </div>
      </div>

      {#if clients.length === 0}
        <p class="muted" style="margin:0;">No client profiles created yet. Use the form above to set up a test client.</p>
      {:else}
        <div class="stack" style="gap:0.6rem;">
          {#each clients as cli (cli.user_id)}
            <div class="dir-row">
              <div>
                <div class="row">
                  <strong>{cli.display_name}</strong>
                  <span class="pill">{cli.status_badge || 'On Track'}</span>
                  {#if cli.unlinked}
                    <span class="pill pill-warn">Unlinked</span>
                  {/if}
                  {#if cli.pre_provisioned}
                    <span class="pill">Awaiting first login</span>
                  {/if}
                </div>
                <div class="muted">
                  {cli.email || 'No email'}
                  {#if cli.phone_number} · {cli.phone_number}{/if}
                  {#if cli.preferred_gym_name} · Gym: {cli.preferred_gym_name}{/if}
                  {#if cli.trainer_name} · Trainer: <strong>{cli.trainer_name}</strong>{/if}
                </div>
              </div>
              <div class="row">
                <select
                  class="mwap-input compact-select"
                  aria-label="Assigned trainer for {cli.display_name}"
                  bind:value={assignDrafts[cli.user_id]}
                >
                  <option value="">Unlinked</option>
                  {#each assignableCoaches as coach (coach.user_id)}
                    <option value={coach.user_id}>{coach.display_name}</option>
                  {/each}
                </select>
                <button
                  type="button"
                  class="mwap-btn"
                  disabled={updatingId === cli.user_id}
                  onclick={() => saveClientAssignment(cli)}
                >
                  Save Trainer
                </button>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <!-- Support Accounts & Future-Ready RBAC Capability Matrix -->
    <section class="mwap-card stack">
      <h2 style="margin:0;">Role Capabilities (Future-Ready RBAC)</h2>
      {#if supportUsers.length > 0}
        <div class="stack" style="gap:0.45rem;">
          <strong class="muted">Support Accounts ({supportUsers.length})</strong>
          {#each supportUsers as sup (sup.user_id)}
            <div class="dir-row">
              <div>
                <strong>{sup.display_name}</strong>
                <div class="muted">{sup.email} · Library Support Only (Zero Client Data)</div>
              </div>
              <span class="pill">support</span>
            </div>
          {/each}
        </div>
      {/if}
      <div class="grid-2">
        {#each ['admin', 'trainer', 'client', 'support'] as roleKey (roleKey)}
          <div class="cap-card stack">
            <strong>{roleKey.toUpperCase()}</strong>
            <div class="row">
              {#each roleMatrix[roleKey] ?? [] as cap (cap)}
                <span class="pill">{cap}</span>
              {/each}
            </div>
            {#if roleKey === 'support'}
              <p class="muted" style="margin:0;">
                Built workouts &amp; global equipment catalog only — strictly zero access to client profiles, goals, programs, workouts, or trainer notes.
              </p>
            {/if}
          </div>
        {/each}
      </div>
    </section>
  </div>
{/if}

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
  }
  .pill-admin {
    background: var(--accent);
    color: var(--accent-ink);
    border-color: var(--accent);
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
  .dir-row {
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
  .compact-select {
    min-height: 36px;
  }
  .cap-card {
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    gap: 0.45rem;
  }
</style>
