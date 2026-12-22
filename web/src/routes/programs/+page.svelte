<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { workspace } from '$lib/fitness.svelte.js';

  interface Workout {
    id: string;
    title: string;
    category: string;
  }
  interface Program {
    id: string;
    client_id: string;
    name: string;
    goal: string;
    weeks: number;
    active: boolean;
  }
  interface Session {
    id: string;
    client_id: string;
    program_id?: string;
    workout_title: string;
    scheduled_date: string;
    sets_reps: string;
    notes: string;
    completed: boolean;
  }

  let workouts = $state<Workout[]>([]);
  let programs = $state<Program[]>([]);
  let sessions = $state<Session[]>([]);

  let targetClientId = $state('');
  let progName = $state('');
  let progGoal = $state('');
  let progWeeks = $state(4);

  let selectedProgramId = $state('');
  let selectedWorkoutId = $state('');
  let schedDate = $state(new Date().toISOString().slice(0, 10));
  let setsReps = $state('3 x 10 @ RPE 7');
  let schedNotes = $state('');

  function clientNameFor(cid: string): string {
    return workspace.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
  }

  async function loadAll(clientId: string) {
    const qs = clientId ? `?client_id=${encodeURIComponent(clientId)}` : '';
    const wQs = clientId ? `?client_id=${encodeURIComponent(clientId)}&match_equipment=1` : '';
    const [w, p, s] = await Promise.all([
      apiFetch<{ workouts: Workout[] }>(`/api/fitness/workouts${wQs}`),
      apiFetch<{ programs: Program[] }>(`/api/fitness/programs${qs}`),
      apiFetch<{ sessions: Session[] }>(`/api/fitness/schedule${qs}`)
    ]);
    workouts = w.workouts ?? [];
    programs = p.programs ?? [];
    sessions = s.sessions ?? [];
    if (workouts.length > 0 && !workouts.some((x) => x.id === selectedWorkoutId)) {
      selectedWorkoutId = workouts[0].id;
    }
    if (programs.length > 0 && !programs.some((x) => x.id === selectedProgramId)) {
      selectedProgramId = programs[0].id;
    }
  }

  async function createProgram(e: SubmitEvent) {
    e.preventDefault();
    const cid = workspace.selectedClientId || targetClientId;
    if (!progName.trim() || !cid) return;
    await apiFetch('/api/fitness/programs', {
      method: 'POST',
      body: JSON.stringify({
        client_id: cid,
        name: progName.trim(),
        goal: progGoal.trim(),
        weeks: Number(progWeeks)
      })
    });
    progName = '';
    progGoal = '';
    await loadAll(workspace.effectiveClientId);
  }

  async function scheduleWorkout(e: SubmitEvent) {
    e.preventDefault();
    const cid = workspace.selectedClientId || targetClientId;
    if (!selectedWorkoutId || !cid) return;
    await apiFetch('/api/fitness/schedule', {
      method: 'POST',
      body: JSON.stringify({
        client_id: cid,
        program_id: selectedProgramId,
        workout_id: selectedWorkoutId,
        scheduled_date: schedDate,
        sets_reps: setsReps.trim(),
        notes: schedNotes.trim()
      })
    });
    schedNotes = '';
    await loadAll(workspace.effectiveClientId);
    await workspace.refresh();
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
  <section class="mwap-card">
    <h1 style="margin:0;">
      {#if workspace.isTrainer && workspace.selectedClient}
        {workspace.selectedClient.display_name}'s Program &amp; Schedule
      {:else if workspace.isTrainer}
        All Clients' Programs &amp; Schedule
      {:else}
        My Training Program &amp; Schedule
      {/if}
    </h1>
    <p class="muted" style="margin:0.2rem 0 0;">
      {#if workspace.isTrainer && workspace.selectedClient}
        Workouts in the picker below are filtered to {workspace.selectedClient.display_name}'s available equipment.
      {:else}
        Build multi-week plans from your workout library and schedule sessions on the calendar.
      {/if}
    </p>
  </section>

  {#if workspace.isTrainer}
    <div class="grid-2">
      <form class="mwap-card stack" onsubmit={createProgram}>
        <h2 style="margin:0;">New Training Program</h2>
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
        <input class="mwap-input" required placeholder="Program name (e.g. 6-Week Hypertrophy)" bind:value={progName} />
        <input class="mwap-input" placeholder="Primary goal (e.g. Build strength, mobility)" bind:value={progGoal} />
        <label class="row">
          <span>Duration (weeks):</span>
          <input type="number" class="mwap-input" min="1" max="52" bind:value={progWeeks} style="width:90px;" />
        </label>
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={!workspace.selectedClient && !targetClientId}>
          Create Program
        </button>
      </form>

      <form class="mwap-card stack" onsubmit={scheduleWorkout}>
        <h2 style="margin:0;">Schedule a Workout</h2>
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
          <span>Workout {workspace.selectedClient ? '(Equipment-Matched)' : 'from Library'}</span>
          <select class="mwap-input" bind:value={selectedWorkoutId}>
            {#each workouts as w (w.id)}
              <option value={w.id}>{w.title} ({w.category})</option>
            {/each}
          </select>
        </label>
        <div class="grid-2">
          <label class="stack">
            <span>Date</span>
            <input type="date" class="mwap-input" bind:value={schedDate} />
          </label>
          <label class="stack">
            <span>Sets &amp; Reps</span>
            <input class="mwap-input" bind:value={setsReps} />
          </label>
        </div>
        <input class="mwap-input" placeholder="Optional coaching notes for this day…" bind:value={schedNotes} />
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={!workspace.selectedClient && !targetClientId}>
          Add to Schedule
        </button>
      </form>
    </div>
  {/if}

  <section class="mwap-card stack">
    <h2 style="margin:0;">Scheduled Calendar ({sessions.length})</h2>
    {#if sessions.length === 0}
      <p class="muted">No workouts scheduled yet.</p>
    {:else}
      {#each sessions as ses (ses.id)}
        <div class="row" style="justify-content:space-between;padding:0.65rem;border-bottom:1px solid var(--border-subtle);">
          <div>
            <strong>{ses.scheduled_date} — {ses.workout_title}</strong>
            {#if workspace.isTrainer && !workspace.selectedClient}
              <span class="pill" style="margin-left:0.4rem;">{clientNameFor(ses.client_id)}</span>
            {/if}
            <div class="muted">{ses.sets_reps} {ses.notes ? `· ${ses.notes}` : ''}</div>
          </div>
          <span class="pill">{ses.completed ? 'Done' : 'Scheduled'}</span>
        </div>
      {/each}
    {/if}
  </section>
</div>
