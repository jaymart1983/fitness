<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';

  interface Reminder {
    id: string;
    client_id: string;
    kind: 'session' | 'hydration' | 'nutrition' | 'checkin';
    title: string;
    message: string;
    schedule_time: string;
    days_of_week: string[];
    channels: string[];
    active: boolean;
    last_sent_at?: string;
  }

  interface CommsRecord {
    id: string;
    direction: string;
    channel: string;
    provider: string;
    peer: string;
    body: string;
    status: string;
    created_at: string;
  }

  let reminders = $state<Reminder[]>([]);
  let records = $state<CommsRecord[]>([]);
  let providers = $state<Record<string, string>>({});

  let targetClientId = $state('');
  let kind = $state<'session' | 'hydration' | 'nutrition' | 'checkin'>('hydration');
  let title = $state('');
  let message = $state('');
  let scheduleTime = $state('09:00');
  let useSMS = $state(true);
  let useEmail = $state(true);
  let usePush = $state(true);

  function clientNameFor(cid: string): string {
    return workspace.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
  }

  async function loadAll(clientId: string) {
    const qs = clientId ? `?client_id=${encodeURIComponent(clientId)}` : '';
    const [remRes, commsRes] = await Promise.all([
      apiFetch<{ reminders: Reminder[] }>(`/api/fitness/reminders${qs}`),
      apiFetch<{ providers: Record<string, string>; records: CommsRecord[] }>('/api/comms/status')
    ]);
    reminders = remRes.reminders ?? [];
    providers = commsRes.providers ?? {};
    records = commsRes.records ?? [];
  }

  async function createReminder(e: SubmitEvent) {
    e.preventDefault();
    const cid = workspace.selectedClientId || targetClientId;
    if (!title.trim() || !message.trim() || !cid) return;
    const channels: string[] = [];
    if (useSMS) channels.push('sms');
    if (useEmail) channels.push('email');
    if (usePush) channels.push('push');

    await apiFetch('/api/fitness/reminders', {
      method: 'POST',
      body: JSON.stringify({
        client_id: cid,
        kind,
        title: title.trim(),
        message: message.trim(),
        schedule_time: scheduleTime,
        days_of_week: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'],
        channels
      })
    });
    title = '';
    message = '';
    await loadAll(workspace.effectiveClientId);
  }

  async function sendNow(id: string) {
    await apiFetch(`/api/fitness/reminders/${encodeURIComponent(id)}/send-now`, { method: 'POST' });
    await loadAll(workspace.effectiveClientId);
  }

  async function deleteReminder(id: string) {
    await apiFetch(`/api/fitness/reminders/${encodeURIComponent(id)}`, { method: 'DELETE' });
    await loadAll(workspace.effectiveClientId);
  }

  $effect(() => {
    const cid = workspace.effectiveClientId;
    if (!targetClientId && workspace.myClients.length > 0) {
      targetClientId = workspace.myClients[0].user_id;
    }
    if (workspace.authenticated) {
      void loadAll(cid);
    }
  });
</script>

<div class="stack">
  <section class="mwap-card row" style="justify-content:space-between;">
    <div>
      <h1 style="margin:0;">
        {#if workspace.isTrainer && workspace.selectedClient}
          Reminders for {workspace.selectedClient.display_name}
        {:else if workspace.isTrainer}
          All Clients' Scheduled Reminders
        {:else}
          My Reminders
        {/if}
      </h1>
      <p class="muted" style="margin:0.2rem 0 0;">
        Build recurring session, hydration, and nutrition nudges. Client replies route straight to your Chat &amp; AI Assistant.
      </p>
    </div>
    <div class="row">
      {#each Object.entries(providers) as [ch, prov] (ch)}
        <span class="pill">{ch.toUpperCase()}: {prov}</span>
      {/each}
    </div>
  </section>

  {#if workspace.isTrainer}
    <form class="mwap-card stack" onsubmit={createReminder}>
      <h2 style="margin:0;">New Reminder</h2>
      <div class="grid-2">
        {#if !workspace.selectedClient}
          <label class="stack">
            <span>Select Client</span>
            <select class="mwap-input" bind:value={targetClientId} required>
              {#each workspace.myClients as cli (cli.user_id)}
                <option value={cli.user_id}>{cli.display_name}</option>
              {/each}
            </select>
          </label>
        {/if}
        <label class="stack">
          <span>Category</span>
          <select class="mwap-input" bind:value={kind}>
            <option value="session">Workout Session</option>
            <option value="hydration">Hydration / Water</option>
            <option value="nutrition">Nutrition / Eating Habits</option>
            <option value="checkin">Weekly Check-In</option>
          </select>
        </label>
        <label class="stack">
          <span>Time (24h HH:MM)</span>
          <input type="time" class="mwap-input" bind:value={scheduleTime} />
        </label>
      </div>
      <input class="mwap-input" required placeholder="Reminder title (e.g. Afternoon Water Check)" bind:value={title} />
      <textarea
        class="mwap-input"
        rows="2"
        required
        placeholder="Message (e.g. How many oz of water have you hit so far? Reply with your number!)"
        bind:value={message}
      ></textarea>
      <div class="row">
        <label class="row"><input type="checkbox" bind:checked={useSMS} /> SMS (Telnyx)</label>
        <label class="row"><input type="checkbox" bind:checked={useEmail} /> Email (Telnyx / Linked Gmail)</label>
        <label class="row"><input type="checkbox" bind:checked={usePush} /> PWA Push</label>
        <button
          type="submit"
          class="mwap-btn mwap-btn-primary"
          disabled={!workspace.selectedClient && !targetClientId}
        >
          Create Reminder
        </button>
      </div>
    </form>
  {/if}

  <section class="mwap-card stack">
    <h2 style="margin:0;">Active Reminders ({reminders.length})</h2>
    {#if reminders.length === 0}
      <p class="muted">No reminders scheduled yet.</p>
    {:else}
      {#each reminders as rem (rem.id)}
        <div class="rem-row">
          <div>
            <div class="row">
              <strong>{rem.title}</strong>
              {#if workspace.isTrainer && !workspace.selectedClient}
                <span class="pill">{clientNameFor(rem.client_id)}</span>
              {/if}
              <span class="pill">{rem.kind}</span>
              <span class="pill">{rem.schedule_time}</span>
              {#each rem.channels as ch (ch)}
                <span class="pill">{ch.toUpperCase()}</span>
              {/each}
            </div>
            <p class="muted" style="margin:0.25rem 0 0;">{rem.message}</p>
          </div>
          {#if workspace.isTrainer}
            <div class="row">
              <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => sendNow(rem.id)}>Send Now</button>
              <button type="button" class="mwap-btn" onclick={() => deleteReminder(rem.id)}>Delete</button>
            </div>
          {/if}
        </div>
      {/each}
    {/if}
  </section>

  {#if workspace.isTrainer}
    <section class="mwap-card stack">
      <h2 style="margin:0;">Recent SMS / Email Delivery &amp; Reply Log</h2>
      {#if records.length === 0}
        <p class="muted">No messages sent or received yet.</p>
      {:else}
        {#each records as rec (rec.id)}
          <div class="row" style="justify-content:space-between;border-bottom:1px solid var(--border-subtle);padding:0.45rem 0;">
            <div>
              <span class="pill">{rec.direction}</span>
              <span class="pill">{rec.channel.toUpperCase()} ({rec.provider})</span>
              <strong>{rec.peer}</strong>: {rec.body}
            </div>
            <span class="pill">{rec.status}</span>
          </div>
        {/each}
      {/if}
    </section>
  {/if}
</div>

<style>
  .rem-row {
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
