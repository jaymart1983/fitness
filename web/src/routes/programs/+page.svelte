<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';

  interface Workout {
    id: string;
    title: string;
    category: string;
  }
  interface Program {
    id: string;
    name: string;
    goal: string;
    weeks: number;
    active: boolean;
  }
  interface Session {
    id: string;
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

  let progName = $state('');
  let progGoal = $state('');
  let progWeeks = $state(4);

  let selectedProgramId = $state('');
  let selectedWorkoutId = $state('');
  let schedDate = $state(new Date().toISOString().slice(0, 10));
  let setsReps = $state('3 x 10 @ RPE 7');
  let schedNotes = $state('');

  async function loadAll() {
    const [w, p, s] = await Promise.all([
      apiFetch<{ workouts: Workout[] }>('/api/fitness/workouts'),
      apiFetch<{ programs: Program[] }>('/api/fitness/programs'),
      apiFetch<{ sessions: Session[] }>('/api/fitness/schedule')
    ]);
    workouts = w.workouts ?? [];
    programs = p.programs ?? [];
    sessions = s.sessions ?? [];
    if (!selectedWorkoutId && workouts.length > 0) selectedWorkoutId = workouts[0].id;
    if (!selectedProgramId && programs.length > 0) selectedProgramId = programs[0].id;
  }

  async function createProgram(e: SubmitEvent) {
    e.preventDefault();
    if (!progName.trim()) return;
    await apiFetch('/api/fitness/programs', {
      method: 'POST',
      body: JSON.stringify({ name: progName.trim(), goal: progGoal.trim(), weeks: Number(progWeeks) })
    });
    progName = '';
    progGoal = '';
    await loadAll();
  }

  async function scheduleWorkout(e: SubmitEvent) {
    e.preventDefault();
    if (!selectedWorkoutId) return;
    await apiFetch('/api/fitness/schedule', {
      method: 'POST',
      body: JSON.stringify({
        program_id: selectedProgramId,
        workout_id: selectedWorkoutId,
        scheduled_date: schedDate,
        sets_reps: setsReps.trim(),
        notes: schedNotes.trim()
      })
    });
    schedNotes = '';
    await loadAll();
  }

  $effect(() => {
    void loadAll();
  });
</script>

<div class="stack">
  <section class="mwap-card">
    <h1 style="margin:0;">Training Programs &amp; Schedule</h1>
    <p class="muted" style="margin:0.2rem 0 0;">
      Assemble workouts from your library into multi-week training plans and schedule sessions onto the client calendar.
    </p>
  </section>

  <div class="grid-2">
    <form class="mwap-card stack" onsubmit={createProgram}>
      <h2 style="margin:0;">New Training Program</h2>
      <input class="mwap-input" required placeholder="Program name (e.g. 6-Week Hypertrophy)" bind:value={progName} />
      <input class="mwap-input" placeholder="Primary goal (e.g. Build strength, mobility)" bind:value={progGoal} />
      <label class="row">
        <span>Duration (weeks):</span>
        <input type="number" class="mwap-input" min="1" max="52" bind:value={progWeeks} style="width:90px;" />
      </label>
      <button type="submit" class="mwap-btn mwap-btn-primary">Create Program</button>
    </form>

    <form class="mwap-card stack" onsubmit={scheduleWorkout}>
      <h2 style="margin:0;">Schedule a Workout</h2>
      <label class="stack">
        <span>Workout from Library</span>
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
      <button type="submit" class="mwap-btn mwap-btn-primary">Add to Schedule</button>
    </form>
  </div>

  <section class="mwap-card stack">
    <h2 style="margin:0;">Scheduled Calendar ({sessions.length})</h2>
    {#if sessions.length === 0}
      <p class="muted">No workouts scheduled yet.</p>
    {:else}
      {#each sessions as ses (ses.id)}
        <div class="row" style="justify-content:space-between;padding:0.65rem;border-bottom:1px solid var(--border-subtle);">
          <div>
            <strong>{ses.scheduled_date} — {ses.workout_title}</strong>
            <div class="muted">{ses.sets_reps} {ses.notes ? `· ${ses.notes}` : ''}</div>
          </div>
          <span class="pill">{ses.completed ? 'Done' : 'Scheduled'}</span>
        </div>
      {/each}
    {/if}
  </section>
</div>
