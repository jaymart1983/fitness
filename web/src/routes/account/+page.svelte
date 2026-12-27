<script lang="ts">
  import { goto } from '$app/navigation';
  import { apiFetch, type SessionUser } from '$lib/mwap/api.js';
  import ConnectGmailCard from '$lib/mwap/components/ConnectGmailCard.svelte';
  import ProfileSettingsPanel from '$lib/mwap/components/ProfileSettingsPanel.svelte';
  import {
    scopeStore,
    type FitnessProfile,
    type LoginHistoryEntry,
    type TrainerNotification
  } from '$lib/fitness/scope.svelte.js';

  let optOutEmail = $state(false);
  let optOutSms = $state(false);
  let optOutChat = $state(false);
  let chatMirrorEmail = $state(false);
  let chatMirrorSms = $state(false);

  let logins = $state<LoginHistoryEntry[]>([]);
  let saving = $state(false);
  let saveMessage = $state('');
  let saveError = $state('');

  async function loadAccount() {
    try {
      const [acctRes, loginRes] = await Promise.all([
        apiFetch<{ account: FitnessProfile }>('/api/fitness/account'),
        apiFetch<{ logins: LoginHistoryEntry[] }>('/api/fitness/account/logins')
      ]);
      const a = acctRes.account;
      optOutEmail = Boolean(a.opt_out_email);
      optOutSms = Boolean(a.opt_out_sms);
      optOutChat = Boolean(a.opt_out_chat);
      chatMirrorEmail = Boolean(a.chat_mirror_email);
      chatMirrorSms = Boolean(a.chat_mirror_sms);
      logins = loginRes.logins ?? [];
    } catch (err) {
      saveError = err instanceof Error ? err.message : 'Failed to load account';
    }
  }

  async function handlePlatformProfileUpdated(u: SessionUser) {
    // PATCH /api/me/profile is the single source of truth and syncs display_name,
    // phone, and address directly into fitness.profiles on the server.
    scopeStore.updateAuthUser(u);
    await scopeStore.refresh();
  }

  async function saveMessagingPreferences(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    saveMessage = '';
    saveError = '';
    try {
      await apiFetch<{ account: FitnessProfile }>('/api/fitness/account', {
        method: 'PUT',
        body: JSON.stringify({
          opt_out_email: optOutEmail,
          opt_out_sms: optOutSms,
          opt_out_chat: optOutChat,
          chat_mirror_email: chatMirrorEmail,
          chat_mirror_sms: chatMirrorSms
        })
      });
      await scopeStore.refresh();
      saveMessage = 'Messaging preferences saved.';
    } catch (err) {
      saveError = err instanceof Error ? err.message : 'Failed to save messaging preferences';
    } finally {
      saving = false;
    }
  }

  async function openNotification(n: TrainerNotification) {
    if (scopeStore.isTrainer && n.client_id && n.kind !== 'unlinked_client') {
      scopeStore.selectClient(n.client_id);
    }
    await goto(n.link_url || '/');
  }

  async function logoutAllSessions() {
    await fetch('/auth/logout-all', { method: 'POST', credentials: 'same-origin' });
    window.location.href = '/';
  }

  $effect(() => {
    void loadAccount();
  });
</script>

<div class="stack account-page">
  <section class="mwap-card row" style="justify-content:space-between;">
    <h1 style="margin:0;">Account &amp; Notifications</h1>
    {#if !scopeStore.isTrainer && !scopeStore.isSupport}
      <a href="/equipment" class="mwap-btn">Open My Gym</a>
    {/if}
  </section>

  <!-- Single source of truth: Profile, Avatar Crop + 28 Preset Icons, Timezone, and Account/Sessions (#profile, #account) -->
  <ProfileSettingsPanel
    user={scopeStore.authUser}
    me={scopeStore.meResponse}
    enabledFields={{ phone: true, address: true, about_me: true, timezone: true }}
    onUpdated={handlePlatformProfileUpdated}
  />

  <!-- Notifications Panel (#notifications) -->
  <section id="notifications" class="mwap-card stack">
    <div class="row" style="justify-content:space-between;">
      <h2 style="margin:0;">Notifications ({scopeStore.notifications.length})</h2>
      <button type="button" class="mwap-btn" onclick={() => scopeStore.refresh()}>Refresh</button>
    </div>
    {#if scopeStore.notifications.length === 0}
      <p class="muted" style="margin:0;">No unread notifications.</p>
    {:else}
      <div class="stack" style="gap:0.5rem;">
        {#each scopeStore.notifications as n (n.id)}
          <button type="button" class="notif-row" onclick={() => openNotification(n)}>
            <div class="row" style="justify-content:space-between;width:100%;">
              <strong>{n.title}</strong>
              <span class="pill">{n.kind.replace('_', ' ')}</span>
            </div>
            <span class="muted">{n.snippet}</span>
          </button>
        {/each}
      </div>
    {/if}
  </section>

  <!-- Messaging & Notification Preferences (Separated cleanly from Profile and My Gym) -->
  <form class="mwap-card stack" onsubmit={saveMessagingPreferences}>
    <h2 style="margin:0;">Messaging &amp; Notification Preferences</h2>

    <div class="sub-panel stack">
      <h3 style="margin:0;">Channel Opt-Outs &amp; Chat Mirroring</h3>
      <div class="grid-2">
        <div class="stack" style="gap:0.45rem;">
          <strong>Opt-Out Preferences</strong>
          <label class="toggle-row">
            <input type="checkbox" bind:checked={optOutEmail} />
            <span>Opt out of Email messages</span>
          </label>
          <label class="toggle-row">
            <input type="checkbox" bind:checked={optOutSms} />
            <span>Opt out of SMS text messages</span>
          </label>
          <label class="toggle-row">
            <input type="checkbox" bind:checked={optOutChat} />
            <span>Opt out of in-app Chat push messages</span>
          </label>
        </div>

        <div class="stack" style="gap:0.45rem;">
          <strong>Chat → Email / SMS Mirroring</strong>
          <label class="toggle-row">
            <input type="checkbox" bind:checked={chatMirrorEmail} disabled={optOutEmail} />
            <span>Send Email notification for new Trainer Chat messages</span>
          </label>
          <label class="toggle-row">
            <input type="checkbox" bind:checked={chatMirrorSms} disabled={optOutSms} />
            <span>Send SMS notification for new Trainer Chat messages</span>
          </label>
          <span class="muted">
            Replying to a mirrored Email or SMS routes directly back into the Chat thread without duplicates.
          </span>
        </div>
      </div>
    </div>

    <div class="row">
      <button type="submit" class="mwap-btn mwap-btn-primary" disabled={saving}>
        {saving ? 'Saving…' : 'Save Messaging Preferences'}
      </button>
      {#if saveMessage}
        <span class="pill">{saveMessage}</span>
      {/if}
      {#if saveError}
        <span class="err-text" role="alert">{saveError}</span>
      {/if}
    </div>
  </form>

  <!-- Connected Gmail Card -->
  <ConnectGmailCard nextPath="/account" />

  <!-- Security & Past Login History -->
  <section class="mwap-card stack">
    <div class="row" style="justify-content:space-between;">
      <h2 style="margin:0;">Security &amp; Past Logins</h2>
      <button type="button" class="mwap-btn" onclick={logoutAllSessions}>Sign Out All Devices</button>
    </div>

    {#if logins.length === 0}
      <p class="muted" style="margin:0;">No logins recorded.</p>
    {:else}
      <div class="table-wrap">
        <table class="logins-table">
          <thead>
            <tr>
              <th>Time (UTC)</th>
              <th>Provider</th>
              <th>IP Address</th>
              <th>Device / Browser</th>
            </tr>
          </thead>
          <tbody>
            {#each logins as entry (entry.id)}
              <tr>
                <td>{new Date(entry.logged_in_at).toLocaleString()}</td>
                <td><span class="pill">{entry.provider}</span></td>
                <td><code>{entry.ip_address || '—'}</code></td>
                <td class="muted">{entry.user_agent || '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>
</div>

<style>
  .account-page {
    min-width: 0;
    max-width: 100%;
    overflow-x: clip;
    box-sizing: border-box;
  }
  .sub-panel {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    min-width: 0;
    max-width: 100%;
    box-sizing: border-box;
  }
  .toggle-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.9rem;
    cursor: pointer;
  }
  .notif-row {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.2rem;
    width: 100%;
    max-width: 100%;
    box-sizing: border-box;
    padding: 0.65rem 0.8rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .notif-row:hover {
    border-color: var(--accent);
  }
  .table-wrap {
    max-width: 100%;
    overflow-x: auto;
  }
  .logins-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.88rem;
  }
  .logins-table th,
  .logins-table td {
    text-align: left;
    padding: 0.5rem 0.6rem;
    border-bottom: 1px solid var(--border-subtle);
  }
  .err-text {
    color: var(--danger);
    font-size: 0.88rem;
    font-weight: 500;
  }
</style>
