<script lang="ts">
  import { page } from '$app/stores';
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore, type ClientRosterEntry } from '$lib/fitness/scope.svelte.js';
  import SafeMarkdown from '$lib/mwap/components/SafeMarkdown.svelte';

  type Channel = 'email' | 'sms' | 'chat';

  interface MessageItem {
    id: string;
    thread_id: string;
    client_id: string;
    trainer_id: string;
    sender_id: string;
    sender_name: string;
    sender_role: string;
    channel: Channel;
    body: string;
    reply_context?: string;
    in_workout_session_id?: string;
    priority: string;
    mirrored_channels?: string[];
    created_at: string;
  }

  interface ThreadView {
    id: string;
    trainer_id: string;
    client_id: string;
    channel: Channel;
    subject?: string;
    priority: string;
    session_id?: string;
    replied_via_chat: boolean;
    last_message_at: string;
    created_at: string;
    client_name: string;
    client_email?: string;
    client_phone?: string;
    client_opt_out_email: boolean;
    client_opt_out_sms: boolean;
    client_opt_out_chat: boolean;
    client_mirror_email: boolean;
    client_mirror_sms: boolean;
    unanswered: boolean;
    messages: MessageItem[];
  }

  interface UnifiedMessage extends MessageItem {
    thread_subject?: string;
    replied_via_chat: boolean;
    unanswered: boolean;
  }

  interface ScheduledMessage {
    id: string;
    trainer_id: string;
    target_scope: 'all' | 'group' | 'clients';
    target_group_id?: string;
    target_client_ids?: string[];
    channels: Channel[];
    subject?: string;
    body: string;
    trigger_kind: 'fixed' | 'before_workout';
    send_at?: string;
    relative_offset_minutes?: number;
    active: boolean;
    last_dispatched_at?: string;
    created_at: string;
  }

  interface FormCheck {
    id: string;
    client_id: string;
    workout_title: string;
    media_asset_id: string;
    client_notes: string;
    ai_evaluation: string;
    trainer_feedback: string;
    status: 'pending' | 'reviewed';
    created_at: string;
  }

  interface WorkoutOption {
    id: string;
    title: string;
  }

  const CHANNELS: { key: Channel; label: string }[] = [
    { key: 'email', label: 'Email' },
    { key: 'sms', label: 'SMS' },
    { key: 'chat', label: 'Chat' }
  ];

  // Loaded data
  let loading = $state(false);
  let errorMsg = $state('');
  let statusMsg = $state('');
  let trainerEmail = $state('');
  let panes = $state<Record<Channel, ThreadView[]>>({ email: [], sms: [], chat: [] });
  let unifiedMessages = $state<UnifiedMessage[]>([]);
  let scheduledMessages = $state<ScheduledMessage[]>([]);
  let formChecks = $state<FormCheck[]>([]);
  let workouts = $state<WorkoutOption[]>([]);

  // Trainer sub-tab
  let trainerTab = $state<'inbox' | 'scheduled' | 'form_checks'>('inbox');

  // Trainer 3-pane compose state
  let composeRecipients = $state<Record<Channel, string[]>>({ email: [], sms: [], chat: [] });
  let composeSubject = $state<Record<Channel, string>>({ email: '', sms: '', chat: '' });
  let composeBody = $state<Record<Channel, string>>({ email: '', sms: '', chat: '' });
  let sendingChannel = $state<Channel | ''>('');
  let threadReplyDrafts = $state<Record<string, string>>({});
  let sendingThreadId = $state('');

  // Trainer Scheduled Message builder state
  let schedTargetScope = $state<'all' | 'group' | 'clients'>('all');
  let schedGroupId = $state('');
  let schedClientIds = $state<string[]>([]);
  let schedTriggerKind = $state<'fixed' | 'before_workout'>('before_workout');
  let schedSendAtLocal = $state('');
  let schedRelativeValue = $state(2);
  let schedRelativeUnit = $state<'hours' | 'days'>('hours');
  let schedChannels = $state<Channel[]>(['email', 'sms', 'chat']);
  let schedSubject = $state('');
  let schedBody = $state('');
  let savingSched = $state(false);
  let dispatchingSchedId = $state('');

  // Client unified compose + cross-channel reply state
  let clientChatBody = $state('');
  let clientInWorkout = $state(false);
  let clientSessionId = $state('');
  let sendingClientChat = $state(false);
  let activeReplyThreadId = $state('');
  let crossReplyBody = $state('');
  let sendingCrossReply = $state(false);

  // Form-check attachment state
  let selectedWorkoutId = $state('');
  let formCheckNotes = $state('');
  let uploadingFormCheck = $state(false);
  let reviewDrafts = $state<Record<string, string>>({});

  // Clients in the currently selected scope (for Trainer multi-recipient picker)
  const scopedClients = $derived.by<ClientRosterEntry[]>(() => {
    if (!scopeStore.isTrainer) return [];
    if (scopeStore.scope.kind === 'client' && scopeStore.selectedClient) {
      return [scopeStore.selectedClient];
    }
    if (scopeStore.scope.kind === 'group' && scopeStore.selectedGroup) {
      const ids = new Set(scopeStore.selectedGroup.client_ids);
      return scopeStore.myClients.filter((c) => ids.has(c.user_id));
    }
    return scopeStore.myClients;
  });

  const allGroups = $derived([...scopeStore.manualGroups, ...scopeStore.autoGymGroups]);

  function isClientOptedOut(cli: ClientRosterEntry | null | undefined, ch: Channel): boolean {
    if (!cli) return false;
    if (ch === 'email') return Boolean(cli.opt_out_email);
    if (ch === 'sms') return Boolean(cli.opt_out_sms);
    return Boolean(cli.opt_out_chat);
  }

  function isPaneOptedOut(ch: Channel): boolean {
    if (scopeStore.scope.kind !== 'client') return false;
    return isClientOptedOut(scopeStore.selectedClient, ch);
  }

  function buildScopeQuery(): string {
    if (!scopeStore.isTrainer) return '';
    if (scopeStore.scope.kind === 'client' && scopeStore.scope.id) {
      return `?scope=${encodeURIComponent('client:' + scopeStore.scope.id)}`;
    }
    if (scopeStore.scope.kind === 'group' && scopeStore.scope.id) {
      return `?scope=${encodeURIComponent('group:' + scopeStore.scope.id)}`;
    }
    return '?scope=all';
  }

  async function loadMessages() {
    if (!scopeStore.authenticated) return;
    loading = true;
    errorMsg = '';
    try {
      const qs = buildScopeQuery();
      const [msgRes, fcRes, wktRes] = await Promise.all([
        apiFetch<{
          trainer_email: string;
          panes: Record<Channel, ThreadView[]>;
          unified_messages: UnifiedMessage[];
          scheduled_messages: ScheduledMessage[];
        }>(`/api/fitness/messages${qs}`),
        apiFetch<{ form_checks: FormCheck[] }>(`/api/fitness/form-checks${qs}`).catch(() => ({ form_checks: [] })),
        apiFetch<{ workouts: WorkoutOption[] }>('/api/fitness/workouts').catch(() => ({ workouts: [] }))
      ]);
      trainerEmail = msgRes.trainer_email ?? '';
      panes = {
        email: msgRes.panes?.email ?? [],
        sms: msgRes.panes?.sms ?? [],
        chat: msgRes.panes?.chat ?? []
      };
      unifiedMessages = msgRes.unified_messages ?? [];
      scheduledMessages = msgRes.scheduled_messages ?? [];
      formChecks = fcRes.form_checks ?? [];
      workouts = wktRes.workouts ?? [];
      if (!selectedWorkoutId && workouts.length > 0) {
        selectedWorkoutId = workouts[0].id;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to load messages';
    } finally {
      loading = false;
    }
  }

  function toggleRecipient(ch: Channel, clientId: string) {
    const cur = composeRecipients[ch];
    const next = cur.includes(clientId) ? cur.filter((id) => id !== clientId) : [...cur, clientId];
    composeRecipients = { ...composeRecipients, [ch]: next };
  }

  function selectAllEligible(ch: Channel) {
    const eligible = scopedClients.filter((c) => !isClientOptedOut(c, ch)).map((c) => c.user_id);
    composeRecipients = { ...composeRecipients, [ch]: eligible };
  }

  function clearRecipients(ch: Channel) {
    composeRecipients = { ...composeRecipients, [ch]: [] };
  }

  async function sendTrainerCompose(ch: Channel, e: SubmitEvent) {
    e.preventDefault();
    const body = (composeBody[ch] ?? '').trim();
    if (!body || sendingChannel) return;

    let targetIds: string[] = [];
    if (scopeStore.scope.kind === 'client' && scopeStore.selectedClient) {
      if (isPaneOptedOut(ch)) return;
      targetIds = [scopeStore.selectedClient.user_id];
    } else {
      targetIds = composeRecipients[ch].filter((id) => {
        const cli = scopedClients.find((c) => c.user_id === id);
        return cli && !isClientOptedOut(cli, ch);
      });
    }

    if (targetIds.length === 0) {
      errorMsg = `Select at least one eligible recipient for ${ch.toUpperCase()}.`;
      return;
    }

    sendingChannel = ch;
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await apiFetch<{ sent: MessageItem[]; skipped: { client_name?: string; reason: string }[] }>(
        '/api/fitness/messages/send',
        {
          method: 'POST',
          body: JSON.stringify({
            channel: ch,
            client_ids: targetIds,
            subject: ch === 'email' ? composeSubject.email.trim() : '',
            body
          })
        }
      );
      composeBody = { ...composeBody, [ch]: '' };
      if (ch === 'email') composeSubject = { ...composeSubject, email: '' };
      const skippedNote =
        res.skipped && res.skipped.length > 0 ? ` (${res.skipped.length} skipped due to opt-out)` : '';
      statusMsg = `Sent individually to ${res.sent.length} client(s) via ${ch.toUpperCase()}${skippedNote}.`;
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : `Failed to send ${ch}`;
    } finally {
      sendingChannel = '';
    }
  }

  async function sendThreadReply(th: ThreadView, e: SubmitEvent) {
    e.preventDefault();
    const body = (threadReplyDrafts[th.id] ?? '').trim();
    if (!body || sendingThreadId) return;
    sendingThreadId = th.id;
    errorMsg = '';
    try {
      await apiFetch('/api/fitness/messages/send', {
        method: 'POST',
        body: JSON.stringify({
          channel: th.channel,
          client_id: th.client_id,
          subject: th.subject || '',
          body
        })
      });
      threadReplyDrafts = { ...threadReplyDrafts, [th.id]: '' };
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to send reply';
    } finally {
      sendingThreadId = '';
    }
  }

  function toggleSchedChannel(ch: Channel) {
    if (schedChannels.includes(ch)) {
      if (schedChannels.length > 1) {
        schedChannels = schedChannels.filter((c) => c !== ch);
      }
    } else {
      schedChannels = [...schedChannels, ch];
    }
  }

  function toggleSchedClient(clientId: string) {
    if (schedClientIds.includes(clientId)) {
      schedClientIds = schedClientIds.filter((id) => id !== clientId);
    } else {
      schedClientIds = [...schedClientIds, clientId];
    }
  }

  async function createScheduledMessage(e: SubmitEvent) {
    e.preventDefault();
    if (!schedBody.trim() || schedChannels.length === 0 || savingSched) return;
    savingSched = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload: Record<string, unknown> = {
        target_scope: schedTargetScope,
        target_group_id: schedTargetScope === 'group' ? schedGroupId : '',
        target_client_ids: schedTargetScope === 'clients' ? schedClientIds : [],
        channels: schedChannels,
        subject: schedSubject.trim(),
        body: schedBody.trim(),
        trigger_kind: schedTriggerKind
      };
      if (schedTriggerKind === 'fixed') {
        if (!schedSendAtLocal) {
          errorMsg = 'Please choose a date and time for a fixed scheduled message.';
          savingSched = false;
          return;
        }
        payload.send_at = new Date(schedSendAtLocal).toISOString();
      } else {
        payload.relative_value = Number(schedRelativeValue) || 1;
        payload.relative_unit = schedRelativeUnit;
      }
      await apiFetch('/api/fitness/scheduled-messages', {
        method: 'POST',
        body: JSON.stringify(payload)
      });
      schedSubject = '';
      schedBody = '';
      statusMsg = 'Scheduled message created.';
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to create scheduled message';
    } finally {
      savingSched = false;
    }
  }

  async function toggleScheduledActive(sm: ScheduledMessage) {
    await apiFetch(`/api/fitness/scheduled-messages/${encodeURIComponent(sm.id)}`, {
      method: 'PUT',
      body: JSON.stringify({ active: !sm.active })
    });
    await loadMessages();
  }

  async function dispatchScheduledNow(sm: ScheduledMessage) {
    dispatchingSchedId = sm.id;
    errorMsg = '';
    statusMsg = '';
    try {
      const res = await apiFetch<{
        dispatched: MessageItem[];
        deduplicated: { client_id: string; suppressed_channel: string }[];
        skipped: { client_id: string; channel: string }[];
      }>(`/api/fitness/scheduled-messages/${encodeURIComponent(sm.id)}/dispatch`, { method: 'POST' });
      const dedupNote =
        res.deduplicated.length > 0
          ? `, ${res.deduplicated.length} duplicate mirror(s) suppressed`
          : '';
      const skipNote = res.skipped.length > 0 ? `, ${res.skipped.length} opted-out skipped` : '';
      statusMsg = `Dispatched ${res.dispatched.length} message(s)${dedupNote}${skipNote}.`;
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to dispatch scheduled message';
    } finally {
      dispatchingSchedId = '';
    }
  }

  async function deleteScheduledMessage(id: string) {
    await apiFetch(`/api/fitness/scheduled-messages/${encodeURIComponent(id)}`, { method: 'DELETE' });
    await loadMessages();
  }

  async function sendClientChat(e: SubmitEvent) {
    e.preventDefault();
    if (!clientChatBody.trim() || sendingClientChat) return;
    sendingClientChat = true;
    errorMsg = '';
    try {
      await apiFetch('/api/fitness/messages/send', {
        method: 'POST',
        body: JSON.stringify({
          channel: 'chat',
          body: clientChatBody.trim(),
          in_workout: clientInWorkout,
          session_id: clientSessionId.trim(),
          priority: clientInWorkout ? 'high' : 'normal'
        })
      });
      clientChatBody = '';
      statusMsg = clientInWorkout
        ? 'High-priority in-workout message sent to your trainer.'
        : 'Message sent to your trainer.';
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to send chat message';
    } finally {
      sendingClientChat = false;
    }
  }

  async function submitCrossChannelReply(threadId: string, e: SubmitEvent) {
    e.preventDefault();
    if (!crossReplyBody.trim() || sendingCrossReply) return;
    sendingCrossReply = true;
    errorMsg = '';
    try {
      await apiFetch(`/api/fitness/messages/threads/${encodeURIComponent(threadId)}/reply-chat`, {
        method: 'POST',
        body: JSON.stringify({
          body: crossReplyBody.trim(),
          in_workout: clientInWorkout,
          session_id: clientSessionId.trim()
        })
      });
      crossReplyBody = '';
      activeReplyThreadId = '';
      statusMsg = 'Replied via Chat — original Email/SMS marked "Replied via chat message".';
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to send cross-channel reply';
    } finally {
      sendingCrossReply = false;
    }
  }

  async function uploadFormCheck(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploadingFormCheck = true;
    errorMsg = '';
    try {
      const resp = await fetch('/api/media/upload', {
        method: 'POST',
        credentials: 'include',
        body: file
      });
      if (!resp.ok) throw new Error('Media upload failed');
      const media = (await resp.json()) as { id: string };
      await apiFetch('/api/fitness/form-checks', {
        method: 'POST',
        body: JSON.stringify({
          client_id: scopeStore.effectiveClientId || scopeStore.me?.user_id,
          workout_id: selectedWorkoutId,
          media_asset_id: media.id,
          client_notes: formCheckNotes.trim()
        })
      });
      formCheckNotes = '';
      statusMsg = 'Form check uploaded and analyzed.';
      await loadMessages();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Upload failed';
    } finally {
      uploadingFormCheck = false;
      input.value = '';
    }
  }

  async function submitFormCheckReview(fcId: string) {
    const fb = (reviewDrafts[fcId] ?? '').trim();
    if (!fb) return;
    await apiFetch(`/api/fitness/form-checks/${encodeURIComponent(fcId)}/review`, {
      method: 'POST',
      body: JSON.stringify({ trainer_feedback: fb, post_to_chat: true })
    });
    reviewDrafts = { ...reviewDrafts, [fcId]: '' };
    await loadMessages();
  }

  function formatTime(iso: string): string {
    if (!iso) return '';
    try {
      return new Date(iso).toLocaleString([], {
        month: 'short',
        day: 'numeric',
        hour: 'numeric',
        minute: '2-digit'
      });
    } catch {
      return iso;
    }
  }

  function formatRelativeOffset(mins?: number): string {
    if (!mins || mins <= 0) return '';
    if (mins % 1440 === 0) {
      const d = mins / 1440;
      return `${d} ${d === 1 ? 'day' : 'days'} before workout`;
    }
    if (mins % 60 === 0) {
      const h = mins / 60;
      return `${h} ${h === 1 ? 'hour' : 'hours'} before workout`;
    }
    return `${mins} min before workout`;
  }

  $effect(() => {
    const inWkt = $page.url.searchParams.get('in_workout');
    const sess = $page.url.searchParams.get('session_id') ?? '';
    if (inWkt === '1' || inWkt === 'true' || sess) {
      clientInWorkout = true;
      if (sess) clientSessionId = sess;
    }
  });

  $effect(() => {
    const _kind = scopeStore.scope.kind;
    const _id = scopeStore.scope.id;
    const _authed = scopeStore.authenticated;
    if (_authed && (_kind || _id || true)) {
      void loadMessages();
    }
  });
</script>

<div class="stack">
  <section class="mwap-card row" style="justify-content:space-between;">
    <div class="stack" style="gap:0.2rem;">
      <div class="row">
        <h1 style="margin:0;">Messages</h1>
        <span class="pill">{scopeStore.scope.label}</span>
        {#if scopeStore.isTrainer && trainerEmail}
          <span class="pill" title="Outbound app email address">From: {trainerEmail}</span>
        {/if}
      </div>
      <p class="muted" style="margin:0;">
        {#if scopeStore.isTrainer}
          Three-pane Email, SMS, and Chat inbox with opt-out protection, Chat mirroring, and deduplicated Scheduled Messages.
        {:else}
          Unified Email, SMS, and Chat thread with your trainer. Unanswered Email/SMS messages can be replied to directly in Chat.
        {/if}
      </p>
    </div>

    {#if scopeStore.isTrainer}
      <div class="row" role="tablist" aria-label="Messages sections">
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={trainerTab === 'inbox'}
          onclick={() => (trainerTab = 'inbox')}
        >
          3-Pane Inbox
        </button>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={trainerTab === 'scheduled'}
          onclick={() => (trainerTab = 'scheduled')}
        >
          Scheduled ({scheduledMessages.length})
        </button>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={trainerTab === 'form_checks'}
          onclick={() => (trainerTab = 'form_checks')}
        >
          Form Checks ({formChecks.length})
        </button>
      </div>
    {/if}
  </section>

  {#if errorMsg}
    <div class="mwap-card banner-error" role="alert">{errorMsg}</div>
  {/if}
  {#if statusMsg}
    <div class="mwap-card banner-status" role="status">{statusMsg}</div>
  {/if}

  {#if loading && panes.email.length === 0 && panes.sms.length === 0 && panes.chat.length === 0 && unifiedMessages.length === 0}
    <section class="mwap-card">
      <p class="muted" style="margin:0;">Loading messages…</p>
    </section>
  {:else if scopeStore.isTrainer}
    {#if trainerTab === 'inbox'}
      <div class="three-pane-grid">
        {#each CHANNELS as ch (ch.key)}
          {@const paneOptedOut = isPaneOptedOut(ch.key)}
          {@const threads = panes[ch.key] ?? []}
          <section
            class="mwap-card pane stack"
            class:pane-opted-out={paneOptedOut}
            aria-label="{ch.label} pane"
          >
            <header class="row" style="justify-content:space-between;">
              <div class="row">
                <h2 style="margin:0;font-size:1.05rem;">{ch.label}</h2>
                <span class="pill">{threads.length}</span>
              </div>
              {#if paneOptedOut}
                <span class="pill pill-opted-out">Client opted out of {ch.label}</span>
              {:else if ch.key === 'chat' && scopeStore.selectedClient && (scopeStore.selectedClient.chat_mirror_email || scopeStore.selectedClient.chat_mirror_sms)}
                <span class="pill">
                  Mirrors:
                  {[
                    scopeStore.selectedClient.chat_mirror_email ? 'Email' : '',
                    scopeStore.selectedClient.chat_mirror_sms ? 'SMS' : ''
                  ]
                    .filter(Boolean)
                    .join(' + ')}
                </span>
              {/if}
            </header>

            <!-- Compose Box -->
            <form class="compose-box stack" onsubmit={(e) => sendTrainerCompose(ch.key, e)}>
              {#if scopeStore.scope.kind !== 'client'}
                <div class="stack" style="gap:0.35rem;">
                  <div class="row" style="justify-content:space-between;">
                    <span class="small-label">Recipients (dispatched individually)</span>
                    <div class="row" style="gap:0.35rem;">
                      <button
                        type="button"
                        class="link-btn"
                        onclick={() => selectAllEligible(ch.key)}
                      >
                        Select eligible
                      </button>
                      <button
                        type="button"
                        class="link-btn"
                        onclick={() => clearRecipients(ch.key)}
                      >
                        Clear
                      </button>
                    </div>
                  </div>
                  {#if scopedClients.length === 0}
                    <span class="muted small-text">No clients in current scope.</span>
                  {:else}
                    <div class="recipient-picker">
                      {#each scopedClients as cli (cli.user_id)}
                        {@const optedOut = isClientOptedOut(cli, ch.key)}
                        <label
                          class="recipient-chip"
                          class:recipient-disabled={optedOut}
                          title={optedOut ? `${cli.display_name} opted out of ${ch.label}` : cli.display_name}
                        >
                          <input
                            type="checkbox"
                            disabled={optedOut}
                            checked={!optedOut && composeRecipients[ch.key].includes(cli.user_id)}
                            onchange={() => toggleRecipient(ch.key, cli.user_id)}
                          />
                          <span>{cli.display_name}</span>
                          {#if optedOut}
                            <span class="opted-tag">(Opted out)</span>
                          {/if}
                        </label>
                      {/each}
                    </div>
                  {/if}
                </div>
              {/if}

              {#if ch.key === 'email'}
                <input
                  class="mwap-input"
                  placeholder="Subject"
                  disabled={paneOptedOut}
                  bind:value={composeSubject.email}
                />
              {/if}

              <textarea
                class="mwap-input"
                rows="2"
                disabled={paneOptedOut}
                placeholder={paneOptedOut
                  ? `Cannot send ${ch.label} — client opted out`
                  : `Write ${ch.label} message…`}
                bind:value={composeBody[ch.key]}
              ></textarea>

              <button
                type="submit"
                class="mwap-btn mwap-btn-primary"
                disabled={paneOptedOut || sendingChannel === ch.key || !composeBody[ch.key].trim()}
              >
                {sendingChannel === ch.key ? 'Sending…' : `Send ${ch.label}`}
              </button>
            </form>

            <!-- Thread List -->
            <div class="thread-list stack">
              {#if threads.length === 0}
                <p class="muted" style="margin:0;">No {ch.label} threads in this scope yet.</p>
              {:else}
                {#each threads as th (th.id)}
                  {@const thOptedOut =
                    (ch.key === 'email' && th.client_opt_out_email) ||
                    (ch.key === 'sms' && th.client_opt_out_sms) ||
                    (ch.key === 'chat' && th.client_opt_out_chat)}
                  <article
                    class="thread-card stack"
                    class:thread-priority={th.priority === 'high' || th.priority === 'in_workout'}
                  >
                    <div class="row" style="justify-content:space-between;">
                      <div class="row" style="gap:0.35rem;">
                        <strong>{th.client_name || th.client_id}</strong>
                        {#if th.priority === 'high' || th.priority === 'in_workout'}
                          <span class="pill pill-priority">High Priority · In-Workout</span>
                        {/if}
                        {#if th.replied_via_chat}
                          <span class="pill pill-cross">Replied via chat message</span>
                        {/if}
                      </div>
                      <span class="muted small-text">{formatTime(th.last_message_at)}</span>
                    </div>

                    {#if th.subject}
                      <div class="small-label">{th.subject}</div>
                    {/if}

                    <div class="msg-list stack">
                      {#each th.messages as m (m.id)}
                        <div class="msg-bubble" class:msg-trainer={m.sender_role === 'trainer'}>
                          <div class="row" style="justify-content:space-between;gap:0.35rem;">
                            <span class="small-label">{m.sender_name}</span>
                            <span class="muted small-text">{formatTime(m.created_at)}</span>
                          </div>
                          {#if m.reply_context}
                            <div class="reply-context-tag">{m.reply_context}</div>
                          {/if}
                          <p style="margin:0.2rem 0 0;white-space:pre-wrap;">{m.body}</p>
                          {#if m.mirrored_channels && m.mirrored_channels.length > 0}
                            <div class="muted small-text" style="margin-top:0.25rem;">
                              Mirrored to {m.mirrored_channels.join(', ').toUpperCase()}
                            </div>
                          {/if}
                        </div>
                      {/each}
                    </div>

                    <form class="row" onsubmit={(e) => sendThreadReply(th, e)}>
                      <input
                        class="mwap-input"
                        style="flex:1;min-width:120px;"
                        disabled={thOptedOut}
                        placeholder={thOptedOut ? 'Opted out' : `Reply via ${ch.label}…`}
                        value={threadReplyDrafts[th.id] ?? ''}
                        oninput={(e) => {
                          threadReplyDrafts = {
                            ...threadReplyDrafts,
                            [th.id]: (e.currentTarget as HTMLInputElement).value
                          };
                        }}
                      />
                      <button
                        type="submit"
                        class="mwap-btn"
                        disabled={thOptedOut || sendingThreadId === th.id || !(threadReplyDrafts[th.id] ?? '').trim()}
                      >
                        Reply
                      </button>
                    </form>
                  </article>
                {/each}
              {/if}
            </div>
          </section>
        {/each}
      </div>
    {:else if trainerTab === 'scheduled'}
      <div class="grid-2">
        <section class="mwap-card stack">
          <h2 style="margin:0;">New Scheduled Message</h2>
          <p class="muted" style="margin:0;">
            Send at an exact date/time or relative to a scheduled workout. When Chat + Email/SMS are both selected,
            duplicate mirrored Email/SMS are automatically suppressed.
          </p>

          <form class="stack" onsubmit={createScheduledMessage}>
            <label class="stack" style="gap:0.25rem;">
              <span class="small-label">Target Audience</span>
              <select class="mwap-input" bind:value={schedTargetScope}>
                <option value="all">ALL Clients (auto-includes future newly-added clients)</option>
                <option value="group">Specific Group (Manual or Gym)</option>
                <option value="clients">Specific Clients</option>
              </select>
            </label>

            {#if schedTargetScope === 'group'}
              <label class="stack" style="gap:0.25rem;">
                <span class="small-label">Select Group</span>
                <select class="mwap-input" bind:value={schedGroupId}>
                  <option value="">Choose a group…</option>
                  {#each allGroups as grp (grp.id)}
                    <option value={grp.id}>
                      {grp.kind === 'gym' ? `Gym: ${grp.name}` : grp.name} ({grp.client_ids.length})
                    </option>
                  {/each}
                </select>
              </label>
            {:else if schedTargetScope === 'clients'}
              <div class="stack" style="gap:0.25rem;">
                <span class="small-label">Select Clients</span>
                <div class="recipient-picker">
                  {#each scopeStore.myClients as cli (cli.user_id)}
                    <label class="recipient-chip">
                      <input
                        type="checkbox"
                        checked={schedClientIds.includes(cli.user_id)}
                        onchange={() => toggleSchedClient(cli.user_id)}
                      />
                      <span>{cli.display_name}</span>
                    </label>
                  {/each}
                </div>
              </div>
            {/if}

            <div class="stack" style="gap:0.25rem;">
              <span class="small-label">Trigger</span>
              <div class="row">
                <label class="recipient-chip">
                  <input type="radio" name="trigger" value="before_workout" bind:group={schedTriggerKind} />
                  <span>Before Scheduled Workout</span>
                </label>
                <label class="recipient-chip">
                  <input type="radio" name="trigger" value="fixed" bind:group={schedTriggerKind} />
                  <span>Specific Date &amp; Time</span>
                </label>
              </div>
            </div>

            {#if schedTriggerKind === 'fixed'}
              <label class="stack" style="gap:0.25rem;">
                <span class="small-label">Send Date &amp; Time</span>
                <input type="datetime-local" class="mwap-input" bind:value={schedSendAtLocal} />
              </label>
            {:else}
              <div class="row">
                <input
                  type="number"
                  min="1"
                  max="365"
                  class="mwap-input"
                  style="width:90px;"
                  bind:value={schedRelativeValue}
                />
                <select class="mwap-input" bind:value={schedRelativeUnit}>
                  <option value="hours">Hours before workout</option>
                  <option value="days">Days before workout</option>
                </select>
              </div>
            {/if}

            <div class="stack" style="gap:0.25rem;">
              <span class="small-label">Channels (select 1 or more)</span>
              <div class="row">
                {#each CHANNELS as ch (ch.key)}
                  <label class="recipient-chip">
                    <input
                      type="checkbox"
                      checked={schedChannels.includes(ch.key)}
                      onchange={() => toggleSchedChannel(ch.key)}
                    />
                    <span>{ch.label}</span>
                  </label>
                {/each}
              </div>
            </div>

            {#if schedChannels.includes('email')}
              <input class="mwap-input" placeholder="Email Subject" bind:value={schedSubject} />
            {/if}

            <textarea
              class="mwap-input"
              rows="3"
              placeholder="Write scheduled message…"
              bind:value={schedBody}
            ></textarea>

            <button
              type="submit"
              class="mwap-btn mwap-btn-primary"
              disabled={savingSched || !schedBody.trim()}
            >
              {savingSched ? 'Saving…' : 'Create Scheduled Message'}
            </button>
          </form>
        </section>

        <section class="mwap-card stack">
          <h2 style="margin:0;">Active Scheduled Messages ({scheduledMessages.length})</h2>
          {#if scheduledMessages.length === 0}
            <p class="muted" style="margin:0;">No scheduled messages configured yet.</p>
          {:else}
            {#each scheduledMessages as sm (sm.id)}
              <article class="thread-card stack">
                <div class="row" style="justify-content:space-between;">
                  <div class="row" style="gap:0.35rem;">
                    <span class="pill">{sm.active ? 'Active' : 'Paused'}</span>
                    <span class="pill">
                      {sm.target_scope === 'all'
                        ? 'ALL Clients (Dynamic)'
                        : sm.target_scope === 'group'
                          ? `Group: ${sm.target_group_id}`
                          : `${sm.target_client_ids?.length ?? 0} Client(s)`}
                    </span>
                    {#each sm.channels as ch (ch)}
                      <span class="pill">{ch.toUpperCase()}</span>
                    {/each}
                  </div>
                  <span class="muted small-text">
                    {sm.trigger_kind === 'fixed'
                      ? formatTime(sm.send_at ?? '')
                      : formatRelativeOffset(sm.relative_offset_minutes)}
                  </span>
                </div>
                {#if sm.subject}
                  <div class="small-label">{sm.subject}</div>
                {/if}
                <p style="margin:0;white-space:pre-wrap;">{sm.body}</p>
                <div class="row">
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    disabled={dispatchingSchedId === sm.id}
                    onclick={() => dispatchScheduledNow(sm)}
                  >
                    {dispatchingSchedId === sm.id ? 'Dispatching…' : 'Dispatch Now'}
                  </button>
                  <button type="button" class="mwap-btn" onclick={() => toggleScheduledActive(sm)}>
                    {sm.active ? 'Pause' : 'Resume'}
                  </button>
                  <button type="button" class="mwap-btn" onclick={() => deleteScheduledMessage(sm.id)}>
                    Delete
                  </button>
                </div>
              </article>
            {/each}
          {/if}
        </section>
      </div>
    {:else}
      <!-- Trainer Form Checks Review Tab -->
      <section class="mwap-card stack">
        <h2 style="margin:0;">Client Form Checks ({formChecks.length})</h2>
        {#if formChecks.length === 0}
          <p class="muted" style="margin:0;">No form checks in this scope yet.</p>
        {:else}
          <div class="grid-2">
            {#each formChecks as fc (fc.id)}
              <article class="thread-card stack">
                <div class="row" style="justify-content:space-between;">
                  <strong>{fc.workout_title}</strong>
                  <span class="pill">{fc.status}</span>
                </div>
                <a href="/api/media/{encodeURIComponent(fc.media_asset_id)}" target="_blank" rel="noreferrer">
                  <img
                    src="/api/media/{encodeURIComponent(fc.media_asset_id)}"
                    alt="Client form check"
                    class="form-check-img"
                  />
                </a>
                {#if fc.client_notes}
                  <p class="muted" style="margin:0;">Client note: {fc.client_notes}</p>
                {/if}
                {#if fc.ai_evaluation}
                  <div class="ai-box">
                    <SafeMarkdown content={fc.ai_evaluation} />
                  </div>
                {/if}
                {#if fc.trainer_feedback}
                  <p style="margin:0;"><strong>Trainer Feedback:</strong> {fc.trainer_feedback}</p>
                {:else}
                  <div class="stack">
                    <textarea
                      class="mwap-input"
                      rows="2"
                      placeholder="Write coaching feedback to post to client chat…"
                      value={reviewDrafts[fc.id] ?? ''}
                      oninput={(e) => {
                        reviewDrafts = { ...reviewDrafts, [fc.id]: (e.currentTarget as HTMLTextAreaElement).value };
                      }}
                    ></textarea>
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      onclick={() => submitFormCheckReview(fc.id)}
                    >
                      Send Feedback to Chat
                    </button>
                  </div>
                {/if}
              </article>
            {/each}
          </div>
        {/if}
      </section>
    {/if}
  {:else}
    <!-- CLIENT VIEW: Single Unified Thread Pane across Chat, Email, SMS + Form Check Upload -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Conversation with Your Trainer</h2>
        <span class="pill">{unifiedMessages.length} messages</span>
      </div>

      {#if unifiedMessages.length === 0}
        <p class="muted" style="margin:0;">
          No messages yet. Send a chat message below to start the conversation!
        </p>
      {:else}
        <div class="stack">
          {#each unifiedMessages as m (m.id)}
            <article
              class="msg-bubble"
              class:msg-trainer={m.sender_role === 'trainer'}
              class:thread-priority={m.priority === 'high' || m.priority === 'in_workout'}
            >
              <div class="row" style="justify-content:space-between;">
                <div class="row" style="gap:0.35rem;">
                  <strong>{m.sender_name}</strong>
                  <span class="pill pill-channel">{m.channel.toUpperCase()}</span>
                  {#if m.priority === 'high' || m.priority === 'in_workout'}
                    <span class="pill pill-priority">In-Workout Priority</span>
                  {/if}
                  {#if m.replied_via_chat && (m.channel === 'email' || m.channel === 'sms')}
                    <span class="pill pill-cross">Replied via chat message</span>
                  {/if}
                </div>
                <span class="muted small-text">{formatTime(m.created_at)}</span>
              </div>

              {#if m.thread_subject}
                <div class="small-label" style="margin-top:0.2rem;">{m.thread_subject}</div>
              {/if}
              {#if m.reply_context}
                <div class="reply-context-tag">{m.reply_context}</div>
              {/if}

              <p style="margin:0.35rem 0 0;white-space:pre-wrap;">{m.body}</p>

              <!-- 1-click Reply on unanswered Email/SMS -> routes to Trainer Chat -->
              {#if m.unanswered && (m.channel === 'email' || m.channel === 'sms')}
                <div style="margin-top:0.5rem;">
                  {#if activeReplyThreadId === m.thread_id}
                    <form class="row" onsubmit={(e) => submitCrossChannelReply(m.thread_id, e)}>
                      <input
                        class="mwap-input"
                        style="flex:1;min-width:180px;"
                        placeholder="Reply via Chat (links to this {m.channel.toUpperCase()})…"
                        bind:value={crossReplyBody}
                      />
                      <button
                        type="submit"
                        class="mwap-btn mwap-btn-primary"
                        disabled={sendingCrossReply || !crossReplyBody.trim()}
                      >
                        {sendingCrossReply ? 'Sending…' : 'Send Chat Reply'}
                      </button>
                      <button
                        type="button"
                        class="mwap-btn"
                        onclick={() => {
                          activeReplyThreadId = '';
                          crossReplyBody = '';
                        }}
                      >
                        Cancel
                      </button>
                    </form>
                  {:else}
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      onclick={() => {
                        activeReplyThreadId = m.thread_id;
                        crossReplyBody = '';
                      }}
                    >
                      Reply via Chat
                    </button>
                  {/if}
                </div>
              {/if}
            </article>
          {/each}
        </div>
      {/if}

      <!-- Client Chat Composer -->
      <form class="compose-box stack" onsubmit={sendClientChat}>
        <div class="row" style="justify-content:space-between;">
          <label class="recipient-chip">
            <input type="checkbox" bind:checked={clientInWorkout} />
            <span>In-Workout High-Priority Chat</span>
          </label>
          {#if clientSessionId}
            <span class="pill pill-priority">Session: {clientSessionId}</span>
          {/if}
        </div>
        <textarea
          class="mwap-input"
          rows="2"
          placeholder="Message your trainer…"
          bind:value={clientChatBody}
        ></textarea>
        <div class="row" style="justify-content:flex-end;">
          <button
            type="submit"
            class="mwap-btn mwap-btn-primary"
            disabled={sendingClientChat || !clientChatBody.trim()}
          >
            {sendingClientChat ? 'Sending…' : clientInWorkout ? 'Send Priority Chat' : 'Send Chat'}
          </button>
        </div>
      </form>
    </section>

    <!-- Client Form-Check Attachment Upload -->
    <section class="mwap-card stack">
      <h2 style="margin:0;">Form Check Attachment Upload</h2>
      <p class="muted" style="margin:0;">
        Upload a form photo or short video clip for instant AI form analysis and trainer feedback.
      </p>
      <div class="row">
        <select class="mwap-input" bind:value={selectedWorkoutId}>
          {#each workouts as w (w.id)}
            <option value={w.id}>{w.title}</option>
          {/each}
        </select>
        <input
          class="mwap-input"
          style="flex:1;min-width:180px;"
          placeholder="Notes (e.g. felt slight hip shift on rep 6)"
          bind:value={formCheckNotes}
        />
        <label class="mwap-btn mwap-btn-primary" style="cursor:pointer;">
          {uploadingFormCheck ? 'Uploading & Analyzing…' : 'Upload Form Photo / Video'}
          <input
            type="file"
            accept="image/*,video/*"
            hidden
            disabled={uploadingFormCheck}
            onchange={uploadFormCheck}
          />
        </label>
      </div>

      {#if formChecks.length > 0}
        <div class="grid-2">
          {#each formChecks as fc (fc.id)}
            <article class="thread-card stack">
              <div class="row" style="justify-content:space-between;">
                <strong>{fc.workout_title}</strong>
                <span class="pill">{fc.status}</span>
              </div>
              <a href="/api/media/{encodeURIComponent(fc.media_asset_id)}" target="_blank" rel="noreferrer">
                <img
                  src="/api/media/{encodeURIComponent(fc.media_asset_id)}"
                  alt="Form check attachment"
                  class="form-check-img"
                />
              </a>
              {#if fc.ai_evaluation}
                <div class="ai-box">
                  <SafeMarkdown content={fc.ai_evaluation} />
                </div>
              {/if}
              {#if fc.trainer_feedback}
                <p style="margin:0;"><strong>Trainer Feedback:</strong> {fc.trainer_feedback}</p>
              {/if}
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .three-pane-grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 1rem;
    align-items: start;
  }
  @media (max-width: 1100px) {
    .three-pane-grid {
      grid-template-columns: 1fr;
    }
  }
  .pane {
    min-width: 0;
  }
  .pane-opted-out {
    opacity: 0.58;
    background: var(--surface-subtle);
  }
  .compose-box {
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
  }
  .recipient-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }
  .recipient-chip {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    padding: 0.2rem 0.55rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface);
    font-size: 0.82rem;
    cursor: pointer;
  }
  .recipient-disabled {
    opacity: 0.5;
    cursor: not-allowed;
    text-decoration: line-through;
    background: var(--surface-subtle);
  }
  .opted-tag {
    font-size: 0.72rem;
    color: var(--text-muted);
    text-decoration: none;
  }
  .thread-card {
    padding: 0.75rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--bg);
  }
  .thread-priority {
    border-color: var(--danger);
    box-shadow: inset 3px 0 0 var(--danger);
  }
  .msg-bubble {
    padding: 0.6rem 0.75rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface);
  }
  .msg-trainer {
    background: var(--surface-2);
  }
  .reply-context-tag {
    display: inline-block;
    margin-top: 0.25rem;
    padding: 0.1rem 0.45rem;
    border-radius: 6px;
    font-size: 0.75rem;
    font-weight: 600;
    background: var(--surface-subtle);
    border: 1px solid var(--border);
    color: var(--text-muted);
  }
  .pill-priority {
    background: var(--danger);
    color: #ffffff;
    border-color: var(--danger);
  }
  .pill-opted-out {
    background: var(--surface-subtle);
    color: var(--text-muted);
  }
  .pill-cross {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-channel {
    font-size: 0.7rem;
    letter-spacing: 0.03em;
  }
  .small-label {
    font-size: 0.8rem;
    font-weight: 600;
  }
  .small-text {
    font-size: 0.76rem;
  }
  .link-btn {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
  }
  .link-btn:hover {
    text-decoration: underline;
  }
  .banner-error {
    border-color: var(--danger);
    color: var(--danger);
    font-weight: 500;
  }
  .banner-status {
    border-color: var(--accent);
    color: var(--accent);
    font-weight: 500;
  }
  .form-check-img {
    max-width: 100%;
    max-height: 200px;
    border-radius: 8px;
    object-fit: cover;
  }
  .ai-box {
    padding: 0.65rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    font-size: 0.88rem;
  }
</style>
