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

  let displayName = $state('');
  let email = $state('');
  let address = $state('');
  let phoneNumber = $state('');
  let avatarAssetId = $state('');
  let preferredGymName = $state('');
  let preferredGymAddress = $state('');
  let preferredGymLat = $state<number | null>(null);
  let preferredGymLng = $state<number | null>(null);
  let optOutEmail = $state(false);
  let optOutSms = $state(false);
  let optOutChat = $state(false);
  let chatMirrorEmail = $state(false);
  let chatMirrorSms = $state(false);
  let goals = $state('');

  let logins = $state<LoginHistoryEntry[]>([]);
  let saving = $state(false);
  let locatingGym = $state(false);
  let saveMessage = $state('');
  let saveError = $state('');

  async function loadAccount() {
    try {
      const [acctRes, loginRes] = await Promise.all([
        apiFetch<{ account: FitnessProfile }>('/api/fitness/account'),
        apiFetch<{ logins: LoginHistoryEntry[] }>('/api/fitness/account/logins')
      ]);
      const a = acctRes.account;
      displayName = a.display_name || '';
      email = a.email || '';
      address = a.address || '';
      phoneNumber = a.phone_number || '';
      avatarAssetId = a.avatar_asset_id || '';
      preferredGymName = a.preferred_gym_name || '';
      preferredGymAddress = a.preferred_gym_address || '';
      preferredGymLat = a.preferred_gym_lat ?? null;
      preferredGymLng = a.preferred_gym_lng ?? null;
      optOutEmail = Boolean(a.opt_out_email);
      optOutSms = Boolean(a.opt_out_sms);
      optOutChat = Boolean(a.opt_out_chat);
      chatMirrorEmail = Boolean(a.chat_mirror_email);
      chatMirrorSms = Boolean(a.chat_mirror_sms);
      goals = a.goals || '';
      logins = loginRes.logins ?? [];
    } catch (err) {
      saveError = err instanceof Error ? err.message : 'Failed to load account';
    }
  }

  async function handlePlatformProfileUpdated(u: SessionUser) {
    scopeStore.updateAuthUser(u);
    const nextName = (u.display_name || displayName).trim();
    const nextPhone = u.profile?.phone ?? phoneNumber;
    const nextAddr = u.profile?.address ?? address;
    displayName = nextName;
    phoneNumber = nextPhone;
    address = nextAddr;
    try {
      await apiFetch('/api/fitness/account', {
        method: 'PUT',
        body: JSON.stringify({
          display_name: nextName,
          email: (u.email || email).trim(),
          address: nextAddr.trim(),
          phone_number: nextPhone.trim(),
          avatar_asset_id: avatarAssetId,
          preferred_gym_name: preferredGymName.trim(),
          preferred_gym_address: preferredGymAddress.trim(),
          preferred_gym_lat: preferredGymLat,
          preferred_gym_lng: preferredGymLng,
          opt_out_email: optOutEmail,
          opt_out_sms: optOutSms,
          opt_out_chat: optOutChat,
          chat_mirror_email: chatMirrorEmail,
          chat_mirror_sms: chatMirrorSms,
          goals: goals.trim()
        })
      });
      await scopeStore.refresh();
    } catch {
      // Platform profile save succeeded; Fitness metadata sync is best-effort.
    }
  }

  function captureGymCoordinates() {
    if (!('geolocation' in navigator)) {
      saveError = 'Geolocation is not supported in this browser.';
      return;
    }
    locatingGym = true;
    saveError = '';
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        preferredGymLat = Number(pos.coords.latitude.toFixed(6));
        preferredGymLng = Number(pos.coords.longitude.toFixed(6));
        locatingGym = false;
      },
      (err) => {
        saveError = err.message || 'Unable to read current coordinates.';
        locatingGym = false;
      },
      { enableHighAccuracy: true, timeout: 10000 }
    );
  }

  async function saveAccount(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    saveMessage = '';
    saveError = '';
    try {
      const res = await apiFetch<{ account: FitnessProfile; auto_assigned?: boolean }>('/api/fitness/account', {
        method: 'PUT',
        body: JSON.stringify({
          display_name: displayName.trim(),
          email: email.trim(),
          address: address.trim(),
          phone_number: phoneNumber.trim(),
          avatar_asset_id: avatarAssetId,
          preferred_gym_name: preferredGymName.trim(),
          preferred_gym_address: preferredGymAddress.trim(),
          preferred_gym_lat: preferredGymLat,
          preferred_gym_lng: preferredGymLng,
          opt_out_email: optOutEmail,
          opt_out_sms: optOutSms,
          opt_out_chat: optOutChat,
          chat_mirror_email: chatMirrorEmail,
          chat_mirror_sms: chatMirrorSms,
          goals: goals.trim()
        })
      });
      await scopeStore.refresh();
      saveMessage = res.auto_assigned
        ? 'Account saved — matched your trainer invite and linked automatically!'
        : 'Account preferences saved.';
    } catch (err) {
      saveError = err instanceof Error ? err.message : 'Failed to save account';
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

<div class="stack">
  <section class="mwap-card row" style="justify-content:space-between;">
    <h1 style="margin:0;">Account &amp; Notifications</h1>
  </section>

  <!-- Standardized @mwap/ui Profile, Avatar Crop + 28 Preset Icons, and Account/Sessions (#profile, #account) -->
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

  <!-- Fitness Gym Preferences & Messaging Opt-Outs -->
  <form class="mwap-card stack" onsubmit={saveAccount}>
    <h2 style="margin:0;">Gym &amp; Messaging Preferences</h2>

    <div class="grid-2">
      <label class="field stack">
        <span>Full Name</span>
        <input class="mwap-input" bind:value={displayName} required />
      </label>
      <label class="field stack">
        <span>Email</span>
        <input type="email" class="mwap-input" bind:value={email} required />
      </label>
      <label class="field stack">
        <span>Phone Number</span>
        <input type="tel" class="mwap-input" placeholder="+1 (555) 555-0100" bind:value={phoneNumber} />
      </label>
      <label class="field stack">
        <span>Home / Mailing Address</span>
        <input class="mwap-input" placeholder="123 Main St, City, ST" bind:value={address} />
      </label>
    </div>

    <div class="sub-panel stack">
      <h3 style="margin:0;">Preferred Gym</h3>
      <div class="grid-2">
        <label class="field stack">
          <span>Gym Name</span>
          <input class="mwap-input" placeholder="e.g. Metro Athletics" bind:value={preferredGymName} />
        </label>
        <label class="field stack">
          <span>Gym Address</span>
          <input class="mwap-input" placeholder="500 Market St, Suite 100" bind:value={preferredGymAddress} />
        </label>
      </div>
      <div class="row">
        <button type="button" class="mwap-btn" disabled={locatingGym} onclick={captureGymCoordinates}>
          {locatingGym ? 'Capturing GPS…' : 'Pin Current GPS Coordinates'}
        </button>
        {#if preferredGymLat !== null && preferredGymLng !== null}
          <span class="pill">GPS: {preferredGymLat}, {preferredGymLng}</span>
        {/if}
      </div>
    </div>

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
        {saving ? 'Saving…' : 'Save Account Changes'}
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
  .field {
    gap: 0.3rem;
    font-size: 0.9rem;
    font-weight: 500;
  }
  .sub-panel {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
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
