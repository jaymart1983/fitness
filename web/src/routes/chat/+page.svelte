<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';
  import ChatPanel from '$lib/mwap/components/ChatPanel.svelte';
  import SafeMarkdown from '$lib/mwap/components/SafeMarkdown.svelte';

  interface Workout {
    id: string;
    title: string;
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
  }

  let workouts = $state<Workout[]>([]);
  let formChecks = $state<FormCheck[]>([]);
  let selectedWorkoutId = $state('');
  let clientNotes = $state('');
  let uploadingCheck = $state(false);
  let feedbackDrafts = $state<Record<string, string>>({});

  async function loadAll(clientId: string) {
    const qs = clientId ? `?client_id=${encodeURIComponent(clientId)}` : '';
    const [w, fc] = await Promise.all([
      apiFetch<{ workouts: Workout[] }>('/api/fitness/workouts'),
      apiFetch<{ form_checks: FormCheck[] }>(`/api/fitness/form-checks${qs}`)
    ]);
    workouts = w.workouts ?? [];
    formChecks = fc.form_checks ?? [];
    if (!selectedWorkoutId && workouts.length > 0) selectedWorkoutId = workouts[0].id;
  }

  async function toggleClientAutoReply() {
    const cli = workspace.selectedClient;
    if (!cli) return;
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(cli.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ ai_auto_reply: !cli.ai_auto_reply })
    });
    await workspace.refresh();
  }

  async function uploadFormCheck(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploadingCheck = true;
    try {
      const resp = await fetch('/api/media/upload', {
        method: 'POST',
        credentials: 'include',
        body: file
      });
      if (!resp.ok) throw new Error('Upload failed');
      const media = (await resp.json()) as { id: string };
      await apiFetch('/api/fitness/form-checks', {
        method: 'POST',
        body: JSON.stringify({
          client_id: workspace.effectiveClientId || workspace.me?.user_id,
          workout_id: selectedWorkoutId,
          media_asset_id: media.id,
          client_notes: clientNotes.trim()
        })
      });
      clientNotes = '';
      await loadAll(workspace.effectiveClientId);
      await workspace.refresh();
    } finally {
      uploadingCheck = false;
      input.value = '';
    }
  }

  async function submitReview(fcId: string) {
    const feedback = (feedbackDrafts[fcId] ?? '').trim();
    if (!feedback) return;
    await apiFetch(`/api/fitness/form-checks/${encodeURIComponent(fcId)}/review`, {
      method: 'POST',
      body: JSON.stringify({ trainer_feedback: feedback, post_to_chat: true })
    });
    await loadAll(workspace.effectiveClientId);
    await workspace.refresh();
  }

  $effect(() => {
    const cid = workspace.effectiveClientId;
    if (workspace.authenticated) {
      void loadAll(cid);
    }
  });
</script>

<div class="stack">
  {#if workspace.me}
    <section class="mwap-card row" style="justify-content:space-between;">
      <div>
        <h1 style="margin:0;">
          {#if workspace.isTrainer && workspace.selectedClient}
            Messages &amp; Form Checks — {workspace.selectedClient.display_name}
          {:else if workspace.isTrainer}
            All Client Messages &amp; Form Checks
          {:else}
            Chat with My Trainer &amp; Form Checks
          {/if}
        </h1>
        <p class="muted" style="margin:0.2rem 0 0;">
          Replies from SMS &amp; Email land here automatically. Trainer AI drafts responses in your coaching voice.
        </p>
      </div>
      {#if workspace.isTrainer && workspace.selectedClient}
        <label class="row" style="cursor:pointer;">
          <input
            type="checkbox"
            checked={workspace.selectedClient.ai_auto_reply}
            onchange={toggleClientAutoReply}
          />
          <span>
            AI Auto-Reply for {workspace.selectedClient.display_name}
            ({workspace.selectedClient.ai_auto_reply ? 'On' : 'Draft & Approve'})
          </span>
        </label>
      {/if}
    </section>

    <ChatPanel
      currentUserId={workspace.me.user_id}
      senderRole={workspace.me.role}
      includeDrafts={workspace.isTrainer}
      initialRoomId={workspace.selectedClient?.room_id ?? ''}
      onStartCall={(room) => {
        const targetId =
          workspace.selectedClient?.user_id ||
          room.entity_id ||
          workspace.me?.trainer_id ||
          'trainer-default';
        const targetName = workspace.selectedClient?.display_name || room.title;
        void workspace.startCall(targetId, targetName, `Video Call — ${targetName}`);
      }}
    />

    <section class="mwap-card stack">
      <h2 style="margin:0;">Form Check Uploads &amp; AI Evaluation</h2>
      <div class="row">
        <select class="mwap-input" bind:value={selectedWorkoutId}>
          {#each workouts as w (w.id)}
            <option value={w.id}>{w.title}</option>
          {/each}
        </select>
        <input
          class="mwap-input"
          style="flex:1;min-width:200px;"
          placeholder="Notes (e.g. felt slight lower back tightness on rep 8)"
          bind:value={clientNotes}
        />
        <label class="mwap-btn mwap-btn-primary" style="cursor:pointer;">
          {uploadingCheck ? 'Analyzing Form…' : 'Upload Form Photo / Video'}
          <input type="file" accept="image/*,video/*" onchange={uploadFormCheck} hidden disabled={uploadingCheck} />
        </label>
      </div>

      {#if formChecks.length === 0}
        <p class="muted">No form checks uploaded yet.</p>
      {:else}
        <div class="grid-2">
          {#each formChecks as fc (fc.id)}
            <article class="mwap-card stack">
              <div class="row" style="justify-content:space-between;">
                <strong>{fc.workout_title}</strong>
                <span class="pill">{fc.status}</span>
              </div>
              <a href="/api/media/{encodeURIComponent(fc.media_asset_id)}" target="_blank" rel="noreferrer">
                <img
                  src="/api/media/{encodeURIComponent(fc.media_asset_id)}"
                  alt="Client form submission"
                  style="max-width:100%;max-height:220px;border-radius:8px;object-fit:cover;"
                />
              </a>
              {#if fc.client_notes}
                <p class="muted" style="margin:0;">Note: {fc.client_notes}</p>
              {/if}
              {#if fc.ai_evaluation}
                <div class="ai-eval-box">
                  <SafeMarkdown content={fc.ai_evaluation} />
                </div>
              {/if}
              {#if fc.trainer_feedback}
                <p style="margin:0;"><strong>Trainer Feedback:</strong> {fc.trainer_feedback}</p>
              {:else if workspace.isTrainer}
                <div class="stack">
                  <textarea
                    class="mwap-input"
                    rows="2"
                    placeholder="Write or refine coaching suggestions to send to client chat…"
                    value={feedbackDrafts[fc.id] ?? ''}
                    oninput={(e) => {
                      feedbackDrafts = { ...feedbackDrafts, [fc.id]: (e.currentTarget as HTMLTextAreaElement).value };
                    }}
                  ></textarea>
                  <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => submitReview(fc.id)}>
                    Send Trainer Feedback to Chat
                  </button>
                </div>
              {/if}
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .ai-eval-box {
    padding: 0.7rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    font-size: 0.9rem;
  }
</style>
