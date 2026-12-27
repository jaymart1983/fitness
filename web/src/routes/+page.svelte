<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import {
    scopeStore,
    type GymMediaItem,
    type OnboardingStatus
  } from '$lib/fitness/scope.svelte.js';

  interface Summary {
    workout_count: number;
    program_count: number;
    session_count: number;
    equipment_count: number;
    pending_checks: number;
    comms_providers?: Record<string, string>;
  }

  interface SessionWorkoutItem {
    workout_id: string;
    workout_title: string;
    target_sets: number;
    target_reps: number;
    target_weight: number;
    unit?: string;
    used_prior_numbers: boolean;
    added_by_role?: string;
    skipped?: boolean;
    skip_reason?: string;
  }

  interface ScheduledSession {
    id: string;
    program_id?: string;
    client_id: string;
    workout_title: string;
    scheduled_date: string;
    start_time?: string;
    duration_minutes?: number;
    status?: string;
    training_mode?: string;
    in_person?: boolean;
    conducted_by_trainer_name?: string;
    trainer_reviewed?: boolean;
    trainer_reviewed_by_name?: string;
    is_self_scheduled?: boolean;
    focus_text?: string;
    focus_video_asset_id?: string;
    focus_audio_asset_id?: string;
    primary_workouts?: SessionWorkoutItem[];
    optional_workouts?: SessionWorkoutItem[];
    sets_reps?: string;
    notes?: string;
    completed: boolean;
    checked_in_at?: string;
    checkin_distance_m?: number;
    checkin_verified: boolean;
    canceled_reason?: string;
  }

  interface SessionWorkoutLog {
    id: string;
    workout_id: string;
    recorded_sets: number;
    recorded_reps: number;
    recorded_weight: number;
    unit: string;
    completed: boolean;
    notes?: string;
  }

  interface TrainerClientNote {
    id: string;
    client_id: string;
    trainer_id: string;
    author_name: string;
    body: string;
    pinned: boolean;
    created_at: string;
    updated_at: string;
  }

  let summary = $state<Summary | null>(null);
  let sessions = $state<ScheduledSession[]>([]);
  let clientNames = $state<Record<string, string>>({});

  // Active Workout PWA Auto-Launch state (Client)
  let activeSession = $state<ScheduledSession | null>(null);
  let activeLogs = $state<SessionWorkoutLog[]>([]);
  let showFullDashboardOverride = $state(false);
  let checkingIn = $state(false);
  let activeStatusMsg = $state('');
  let activeAddTitle = $state('');
  let activeAddBucket = $state<'primary' | 'optional'>('optional');
  let activeSkipWorkoutId = $state('');
  let activeSkipReason = $state('');
  let activeLogDrafts = $state<
    Record<string, { sets: number; reps: number; weight: number; unit: string; completed: boolean; notes: string }>
  >({});

  // Trainer client status & sharing state
  let editBadge = $state('On Track');
  let editNote = $state('');
  let shareTrainerId = $state('');
  let statusSaved = $state('');

  // Trainer-only private client notes state (never fetched or rendered for clients)
  let trainerNotes = $state<TrainerClientNote[]>([]);
  let notesLoading = $state(false);
  let newNoteBody = $state('');
  let newNotePinned = $state(false);
  let noteSaving = $state(false);
  let noteFeedback = $state('');
  let noteError = $state('');
  let editingNoteId = $state<string | null>(null);
  let editingNoteBody = $state('');
  let editingNotePinned = $state(false);

  // Client Guided Onboarding Checklist state
  let onbName = $state('');
  let onbPhone = $state('');
  let onbAddress = $state('');
  let onbGoals = $state('');
  let onbHealth = $state('');
  let onbHealthAccepted = $state(false);
  let onbSaving = $state<'profile' | 'goals' | 'health' | ''>('');
  let onbFeedback = $state('');
  let onbError = $state('');
  let onbStatus = $state<OnboardingStatus | null>(null);

  // Trainer/Admin Client Onboarding Inspection state (Goals, My Gym, & authorized Health Concerns)
  let clientOnboardingView = $state<{
    goals?: string;
    health_concerns?: string;
    can_view_health_concerns: boolean;
    gym_type?: string;
    preferred_gym_name?: string;
    preferred_gym_address?: string;
    gym_notes?: string;
    gym_media: GymMediaItem[];
    equipment_count: number;
    onboarding: OnboardingStatus | null;
  } | null>(null);

  const HEALTH_DISCLAIMER_FALLBACK =
    'Privacy Notice: This app is not HIPAA-certified. Every effort is taken to keep your health information completely private and safe, and it is shared only with your assigned trainer and authorized administrators.';

  const effectiveOnboarding = $derived(onbStatus ?? scopeStore.onboarding);
  const onboardingPct = $derived.by(() => {
    const st = effectiveOnboarding;
    if (!st || !st.total_count) return 0;
    return Math.round((st.completed_count / st.total_count) * 100);
  });

  function hydrateOnboardingDraft() {
    const me = scopeStore.me;
    if (!me) return;
    onbName = me.display_name || '';
    onbPhone = me.phone_number || '';
    onbAddress = me.address || '';
    onbGoals = me.goals || '';
    onbHealth = me.health_concerns || '';
    onbHealthAccepted = Boolean(me.health_disclaimer_accepted_at);
    onbStatus = scopeStore.onboarding;
  }

  async function saveOnboardingStep(step: 'profile' | 'goals' | 'health', e: SubmitEvent) {
    e.preventDefault();
    if (onbSaving) return;
    onbError = '';
    onbFeedback = '';
    if (step === 'health' && !onbHealthAccepted) {
      onbError = 'Please acknowledge the Privacy Notice checkbox before saving your health information.';
      return;
    }
    onbSaving = step;
    try {
      const payload: Record<string, unknown> = {};
      if (step === 'profile') {
        payload.display_name = onbName.trim();
        payload.phone_number = onbPhone.trim();
        payload.address = onbAddress.trim();
      } else if (step === 'goals') {
        payload.goals = onbGoals.trim();
      } else if (step === 'health') {
        payload.health_concerns = onbHealth.trim();
        payload.accept_health_disclaimer = onbHealthAccepted;
      }
      const res = await apiFetch<{ onboarding: OnboardingStatus }>('/api/fitness/onboarding', {
        method: 'PUT',
        body: JSON.stringify(payload)
      });
      onbStatus = res.onboarding;
      onbFeedback =
        step === 'profile'
          ? 'Profile saved.'
          : step === 'goals'
            ? 'Fitness goals saved.'
            : 'Health notes saved.';
      await scopeStore.refresh();
    } catch (err) {
      onbError = err instanceof Error ? err.message : 'Unable to save setup step.';
    } finally {
      onbSaving = '';
    }
  }

  async function loadClientOnboardingView(clientId: string) {
    if (!scopeStore.isTrainer || !clientId) {
      clientOnboardingView = null;
      return;
    }
    try {
      const res = await apiFetch<{
        profile?: {
          goals?: string;
          health_concerns?: string;
          gym_type?: string;
          preferred_gym_name?: string;
          preferred_gym_address?: string;
          gym_notes?: string;
          gym_media?: GymMediaItem[];
        };
        can_view_health_concerns?: boolean;
        onboarding?: OnboardingStatus;
        equipment?: { id: string }[];
      }>(`/api/fitness/clients/${encodeURIComponent(clientId)}/onboarding`);
      clientOnboardingView = {
        goals: res.profile?.goals,
        health_concerns: res.profile?.health_concerns,
        can_view_health_concerns: Boolean(res.can_view_health_concerns),
        gym_type: res.profile?.gym_type,
        preferred_gym_name: res.profile?.preferred_gym_name,
        preferred_gym_address: res.profile?.preferred_gym_address,
        gym_notes: res.profile?.gym_notes,
        gym_media: res.profile?.gym_media ?? [],
        equipment_count: res.equipment?.length ?? 0,
        onboarding: res.onboarding ?? null
      };
    } catch {
      clientOnboardingView = null;
    }
  }

  const upcomingSessions = $derived(
    sessions.filter((s) => !s.completed && s.status !== 'completed' && s.status !== 'canceled').slice(0, 6)
  );
  const canceledSessions = $derived(sessions.filter((s) => s.status === 'canceled'));
  const recentCheckIns = $derived(sessions.filter((s) => Boolean(s.checked_in_at)).slice(0, 5));
  const priorityNotifications = $derived(scopeStore.notifications.slice(0, 6));

  function seedActiveDrafts(ses: ScheduledSession, logs: SessionWorkoutLog[]) {
    const next: typeof activeLogDrafts = {};
    const all = [...(ses.primary_workouts ?? []), ...(ses.optional_workouts ?? [])];
    for (const w of all) {
      const existing = logs.find((l) => l.workout_id === w.workout_id);
      next[w.workout_id] = {
        sets: existing ? existing.recorded_sets : w.target_sets || 3,
        reps: existing ? existing.recorded_reps : w.target_reps || 10,
        weight: existing ? existing.recorded_weight : w.target_weight || 0,
        unit: existing?.unit || w.unit || 'lb',
        completed: existing ? existing.completed : false,
        notes: existing?.notes || ''
      };
    }
    activeLogDrafts = next;
  }

  async function loadDashboard() {
    if (!scopeStore.authenticated || !scopeStore.me) return;
    const qs = scopeStore.scopeQueryString ? `?${scopeStore.scopeQueryString}` : '';

    // For Clients, check if there is an active scheduled workout window (±45 min) to auto-launch.
    if (!scopeStore.isTrainer) {
      const activeRes = await apiFetch<{
        active: boolean;
        session: ScheduledSession | null;
        logs?: SessionWorkoutLog[];
      }>(`/api/fitness/schedule/active?now=${encodeURIComponent(new Date().toISOString())}`).catch(() => ({
        active: false,
        session: null,
        logs: []
      }));
      if (activeRes.active && activeRes.session) {
        activeSession = activeRes.session;
        activeLogs = activeRes.logs ?? [];
        seedActiveDrafts(activeRes.session, activeLogs);
      } else {
        activeSession = null;
        activeLogs = [];
      }
    } else {
      activeSession = null;
      activeLogs = [];
    }

    const [sum, sched] = await Promise.all([
      apiFetch<Summary>(`/api/fitness/summary${qs}`),
      apiFetch<{ sessions: ScheduledSession[]; client_names?: Record<string, string> }>(`/api/fitness/schedule${qs}`)
    ]);
    summary = sum;
    sessions = sched.sessions ?? [];
    clientNames = sched.client_names ?? {};
  }

  async function activeCheckInGPS() {
    if (!activeSession) return;
    const sid = activeSession.id;
    checkingIn = true;
    activeStatusMsg = '';
    const post = async (lat?: number, lng?: number) => {
      try {
        const body: Record<string, number> = {};
        if (typeof lat === 'number' && typeof lng === 'number') {
          body.lat = lat;
          body.lng = lng;
        }
        const res = await apiFetch<{
          at_preferred_gym: boolean;
          distance_meters?: number | null;
          preferred_gym_name?: string;
        }>(`/api/fitness/schedule/${encodeURIComponent(sid)}/checkin`, {
          method: 'POST',
          body: JSON.stringify(body)
        });
        activeStatusMsg = res.at_preferred_gym
          ? `Checked in & verified at ${res.preferred_gym_name || 'Preferred Gym'} (${Math.round(res.distance_meters ?? 0)}m).`
          : 'Checked in! Log your sets below.';
        await loadDashboard();
      } finally {
        checkingIn = false;
      }
    };

    if (typeof navigator !== 'undefined' && 'geolocation' in navigator) {
      navigator.geolocation.getCurrentPosition(
        (pos) => void post(pos.coords.latitude, pos.coords.longitude),
        () => void post(),
        { enableHighAccuracy: true, timeout: 6000 }
      );
    } else {
      await post();
    }
  }

  async function saveActiveWorkoutLog(item: SessionWorkoutItem, isOptional: boolean) {
    if (!activeSession) return;
    const draft = activeLogDrafts[item.workout_id];
    if (!draft) return;
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(activeSession.id)}/logs`, {
      method: 'POST',
      body: JSON.stringify({
        workout_id: item.workout_id,
        workout_title: item.workout_title,
        is_optional: isOptional,
        target_sets: item.target_sets,
        target_reps: item.target_reps,
        target_weight: item.target_weight,
        recorded_sets: Number(draft.sets) || 0,
        recorded_reps: Number(draft.reps) || 0,
        recorded_weight: Number(draft.weight) || 0,
        unit: draft.unit || item.unit || 'lb',
        used_prior_numbers: item.used_prior_numbers,
        completed: draft.completed,
        notes: draft.notes.trim()
      })
    });
    activeStatusMsg = `Saved ${item.workout_title}: ${draft.sets}×${draft.reps} @ ${draft.weight} ${draft.unit}.`;
    await loadDashboard();
  }

  async function completeActiveSession() {
    if (!activeSession) return;
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(activeSession.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ completed: true })
    });
    activeStatusMsg = 'Workout completed! Great job.';
    await loadDashboard();
  }

  async function addActiveExercise(e: SubmitEvent) {
    e.preventDefault();
    if (!activeSession || !activeAddTitle.trim()) return;
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(activeSession.id)}/exercises`, {
      method: 'POST',
      body: JSON.stringify({
        workout_title: activeAddTitle.trim(),
        bucket: activeAddBucket
      })
    });
    activeStatusMsg = `Added "${activeAddTitle.trim()}" to workout.`;
    activeAddTitle = '';
    await loadDashboard();
  }

  async function removeActiveExercise(workoutId: string, bucket: 'primary' | 'optional') {
    if (!activeSession) return;
    await apiFetch(
      `/api/fitness/schedule/${encodeURIComponent(activeSession.id)}/exercises/${encodeURIComponent(workoutId)}?bucket=${bucket}`,
      { method: 'DELETE' }
    );
    activeStatusMsg = 'Exercise removed.';
    await loadDashboard();
  }

  async function submitActiveSkip(workoutId: string, bucket: 'primary' | 'optional', skipped: boolean) {
    if (!activeSession) return;
    const reason = activeSkipReason.trim();
    if (skipped && !reason) {
      activeStatusMsg = 'Please enter a reason for skipping this exercise.';
      return;
    }
    await apiFetch(
      `/api/fitness/schedule/${encodeURIComponent(activeSession.id)}/exercises/${encodeURIComponent(workoutId)}/skip`,
      {
        method: 'POST',
        body: JSON.stringify({ skipped, reason, bucket })
      }
    );
    activeSkipWorkoutId = '';
    activeSkipReason = '';
    activeStatusMsg = skipped ? 'Exercise skipped with reason saved.' : 'Skip cleared.';
    await loadDashboard();
  }

  async function saveClientStatus(e: SubmitEvent) {
    e.preventDefault();
    const cli = scopeStore.selectedClient;
    if (!cli) return;
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(cli.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ status_badge: editBadge, status_note: editNote.trim() })
    });
    statusSaved = 'Status updated!';
    await scopeStore.refresh();
  }

  async function shareClient() {
    const cli = scopeStore.selectedClient;
    if (!cli || !shareTrainerId) return;
    await apiFetch(`/api/fitness/clients/${encodeURIComponent(cli.user_id)}/share`, {
      method: 'POST',
      body: JSON.stringify({ trainer_id: shareTrainerId })
    });
    shareTrainerId = '';
    await scopeStore.refresh();
  }

  async function revokeShare(trainerId: string) {
    const cli = scopeStore.selectedClient;
    if (!cli) return;
    await apiFetch(
      `/api/fitness/clients/${encodeURIComponent(cli.user_id)}/share/${encodeURIComponent(trainerId)}`,
      { method: 'DELETE' }
    );
    await scopeStore.refresh();
  }

  async function toggleComplete(ses: ScheduledSession) {
    await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ completed: !ses.completed })
    });
    await loadDashboard();
  }

  function formatNoteTimestamp(iso: string): string {
    try {
      return new Date(iso).toLocaleString(undefined, {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
        hour: 'numeric',
        minute: '2-digit'
      });
    } catch {
      return iso;
    }
  }

  async function loadTrainerNotes(clientId: string) {
    if (!scopeStore.isTrainer || !clientId) {
      trainerNotes = [];
      return;
    }
    notesLoading = true;
    noteError = '';
    try {
      const res = await apiFetch<{ notes: TrainerClientNote[] }>(
        `/api/fitness/clients/${encodeURIComponent(clientId)}/notes`
      );
      trainerNotes = res.notes ?? [];
    } catch (err) {
      noteError = err instanceof Error ? err.message : 'Unable to load trainer notes.';
      trainerNotes = [];
    } finally {
      notesLoading = false;
    }
  }

  async function addTrainerNote(e: SubmitEvent) {
    e.preventDefault();
    const cli = scopeStore.selectedClient;
    if (!scopeStore.isTrainer || !cli || !newNoteBody.trim() || noteSaving) return;
    noteSaving = true;
    noteFeedback = '';
    noteError = '';
    try {
      await apiFetch<TrainerClientNote>(`/api/fitness/clients/${encodeURIComponent(cli.user_id)}/notes`, {
        method: 'POST',
        body: JSON.stringify({
          body: newNoteBody.trim(),
          pinned: newNotePinned
        })
      });
      newNoteBody = '';
      newNotePinned = false;
      noteFeedback = 'Note saved.';
      await loadTrainerNotes(cli.user_id);
    } catch (err) {
      noteError = err instanceof Error ? err.message : 'Failed to save note.';
    } finally {
      noteSaving = false;
    }
  }

  function startEditNote(note: TrainerClientNote) {
    editingNoteId = note.id;
    editingNoteBody = note.body;
    editingNotePinned = note.pinned;
    noteFeedback = '';
    noteError = '';
  }

  function cancelEditNote() {
    editingNoteId = null;
    editingNoteBody = '';
    editingNotePinned = false;
  }

  async function saveEditNote(note: TrainerClientNote) {
    const cli = scopeStore.selectedClient;
    if (!scopeStore.isTrainer || !cli || !editingNoteBody.trim() || noteSaving) return;
    noteSaving = true;
    noteFeedback = '';
    noteError = '';
    try {
      await apiFetch<TrainerClientNote>(
        `/api/fitness/clients/${encodeURIComponent(cli.user_id)}/notes/${encodeURIComponent(note.id)}`,
        {
          method: 'PATCH',
          body: JSON.stringify({
            body: editingNoteBody.trim(),
            pinned: editingNotePinned
          })
        }
      );
      editingNoteId = null;
      noteFeedback = 'Note updated.';
      await loadTrainerNotes(cli.user_id);
    } catch (err) {
      noteError = err instanceof Error ? err.message : 'Failed to update note.';
    } finally {
      noteSaving = false;
    }
  }

  async function togglePinNote(note: TrainerClientNote) {
    const cli = scopeStore.selectedClient;
    if (!scopeStore.isTrainer || !cli || noteSaving) return;
    noteSaving = true;
    noteError = '';
    try {
      await apiFetch<TrainerClientNote>(
        `/api/fitness/clients/${encodeURIComponent(cli.user_id)}/notes/${encodeURIComponent(note.id)}`,
        {
          method: 'PATCH',
          body: JSON.stringify({ pinned: !note.pinned })
        }
      );
      await loadTrainerNotes(cli.user_id);
    } catch (err) {
      noteError = err instanceof Error ? err.message : 'Failed to update pin state.';
    } finally {
      noteSaving = false;
    }
  }

  async function deleteTrainerNote(note: TrainerClientNote) {
    const cli = scopeStore.selectedClient;
    if (!scopeStore.isTrainer || !cli || noteSaving) return;
    noteSaving = true;
    noteFeedback = '';
    noteError = '';
    try {
      await apiFetch(
        `/api/fitness/clients/${encodeURIComponent(cli.user_id)}/notes/${encodeURIComponent(note.id)}`,
        { method: 'DELETE' }
      );
      if (editingNoteId === note.id) {
        cancelEditNote();
      }
      noteFeedback = 'Note deleted.';
      await loadTrainerNotes(cli.user_id);
    } catch (err) {
      noteError = err instanceof Error ? err.message : 'Failed to delete note.';
    } finally {
      noteSaving = false;
    }
  }

  $effect(() => {
    void scopeStore.scopeQueryString;
    const cli = scopeStore.selectedClient;
    if (cli) {
      editBadge = cli.status_badge || 'On Track';
      editNote = cli.status_note || '';
    }
    statusSaved = '';
    noteFeedback = '';
    noteError = '';
    editingNoteId = null;
    if (scopeStore.authenticated) {
      if (!scopeStore.isTrainer && !scopeStore.isSupport) {
        hydrateOnboardingDraft();
      }
      void loadDashboard();
      if (scopeStore.isTrainer && cli) {
        void loadTrainerNotes(cli.user_id);
        void loadClientOnboardingView(cli.user_id);
      } else {
        trainerNotes = [];
        clientOnboardingView = null;
      }
    }
  });
</script>

{#if scopeStore.me}
  <!-- Client Active Workout Auto-Launch Mode -->
  {#if !scopeStore.isTrainer && activeSession && !showFullDashboardOverride}
    <div class="stack">
      <section class="mwap-card active-hero stack">
        <div class="row" style="justify-content:space-between;align-items:flex-start;">
          <div>
            <div class="row">
              <span class="pill pill-live">Active Workout Window</span>
              {#if activeSession.trainer_reviewed}
                <span class="pill pill-live">
                  ✓ Reviewed{activeSession.trainer_reviewed_by_name ? ` by ${activeSession.trainer_reviewed_by_name}` : ''}
                </span>
              {/if}
            </div>
            <h1 style="margin:0.35rem 0 0;">{activeSession.workout_title}</h1>
            <p class="muted" style="margin:0.2rem 0 0;">
              {activeSession.scheduled_date}
              {#if activeSession.start_time} · {activeSession.start_time}{/if}
              {#if activeSession.duration_minutes} · {activeSession.duration_minutes} min{/if}
            </p>
          </div>
          <div class="row">
            <a
              href="/messages?in_workout=1&session_id={encodeURIComponent(activeSession.id)}"
              class="mwap-btn mwap-btn-primary"
            >
              Message Trainer
            </a>
            <button
              type="button"
              class="mwap-btn"
              disabled={checkingIn}
              onclick={activeCheckInGPS}
            >
              {checkingIn ? 'Locating…' : activeSession.checked_in_at ? 'Re-Check In (GPS)' : 'Check In (GPS)'}
            </button>
            <button type="button" class="mwap-btn" onclick={() => (showFullDashboardOverride = true)}>
              Full Dashboard
            </button>
          </div>
        </div>

        {#if activeSession.checked_in_at}
          <div class="row">
            <span class="pill pill-live">
              {activeSession.checkin_verified ? 'Verified at Preferred Gym' : 'Checked In'}
            </span>
            <span class="muted">
              {new Date(activeSession.checked_in_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}
              {#if typeof activeSession.checkin_distance_m === 'number'}
                · {Math.round(activeSession.checkin_distance_m)}m from preferred gym
              {/if}
            </span>
          </div>
        {/if}

        {#if activeStatusMsg}
          <div class="muted" role="status" aria-live="polite"><strong>{activeStatusMsg}</strong></div>
        {/if}

        {#if activeSession.focus_text || activeSession.focus_video_asset_id || activeSession.focus_audio_asset_id}
          <div class="focus-panel stack">
            <strong>Trainer Focus Brief</strong>
            {#if activeSession.focus_text}<p style="margin:0;">{activeSession.focus_text}</p>{/if}
            {#if activeSession.focus_video_asset_id}
              <div class="stack" style="gap:0.25rem;">
                <span class="muted">Focus Video</span>
                <video
                  controls
                  playsinline
                  src="/api/media/{encodeURIComponent(activeSession.focus_video_asset_id)}"
                  style="width:100%;max-width:440px;max-height:240px;border-radius:var(--r-md);background:#0d1117;"
                >
                  <track kind="captions" />
                </video>
              </div>
            {/if}
            {#if activeSession.focus_audio_asset_id}
              <div class="stack" style="gap:0.25rem;">
                <span class="muted">Focus Audio</span>
                <audio
                  controls
                  src="/api/media/{encodeURIComponent(activeSession.focus_audio_asset_id)}"
                  style="width:100%;max-width:440px;height:38px;"
                ></audio>
              </div>
            {/if}
          </div>
        {/if}
      </section>

      {#if activeSession.primary_workouts && activeSession.primary_workouts.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">Primary Workouts</h2>
          {#each activeSession.primary_workouts as w (w.workout_id)}
            {@const draft = activeLogDrafts[w.workout_id]}
            <div class="session-row">
              <div>
                <div class="row">
                  <strong>{w.workout_title}</strong>
                  {#if w.added_by_role === 'client'}
                    <span class="pill">Added by Client</span>
                  {/if}
                  {#if w.skipped}
                    <span class="pill" style="border-color:var(--danger);color:var(--danger);">Skipped</span>
                  {/if}
                </div>
                <div class="muted">
                  Target: {w.target_sets}×{w.target_reps} @ {w.target_weight} {w.unit || 'lb'}
                  {#if w.used_prior_numbers} · Prior numbers used{/if}
                </div>
                {#if w.skipped && w.skip_reason}
                  <div class="err-text">Skip reason: {w.skip_reason}</div>
                {/if}
              </div>
              <div class="row">
                {#if w.skipped}
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => submitActiveSkip(w.workout_id, 'primary', false)}
                  >
                    Undo Skip
                  </button>
                {:else}
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => {
                      activeSkipWorkoutId = w.workout_id;
                      activeSkipReason = '';
                    }}
                  >
                    Skip
                  </button>
                {/if}
                {#if w.added_by_role === 'client'}
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => removeActiveExercise(w.workout_id, 'primary')}
                  >
                    Remove
                  </button>
                {/if}
              </div>
              {#if activeSkipWorkoutId === w.workout_id}
                <form
                  class="row"
                  style="width:100%;"
                  onsubmit={(e) => {
                    e.preventDefault();
                    void submitActiveSkip(w.workout_id, 'primary', true);
                  }}
                >
                  <input
                    class="mwap-input"
                    style="flex:1;min-width:200px;"
                    required
                    placeholder="Reason for skipping (e.g., equipment busy, discomfort)…"
                    bind:value={activeSkipReason}
                  />
                  <button type="submit" class="mwap-btn mwap-btn-primary">Confirm Skip</button>
                  <button type="button" class="mwap-btn" onclick={() => (activeSkipWorkoutId = '')}>Cancel</button>
                </form>
              {/if}
              {#if draft && !w.skipped}
                <div class="row">
                  <label class="mini-field">
                    <span>Sets</span>
                    <input type="number" min="0" class="mwap-input" bind:value={draft.sets} />
                  </label>
                  <label class="mini-field">
                    <span>Reps</span>
                    <input type="number" min="0" class="mwap-input" bind:value={draft.reps} />
                  </label>
                  <label class="mini-field">
                    <span>Weight</span>
                    <input type="number" min="0" step="2.5" class="mwap-input" bind:value={draft.weight} />
                  </label>
                  <label class="row" style="padding-top:1rem;">
                    <input type="checkbox" bind:checked={draft.completed} />
                    <span>Done</span>
                  </label>
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    style="margin-top:1rem;"
                    onclick={() => saveActiveWorkoutLog(w, false)}
                  >
                    Save
                  </button>
                </div>
              {/if}
            </div>
          {/each}
        </section>
      {/if}

      <section class="mwap-card stack">
        <h2 style="margin:0;">Add Extra Exercise</h2>
        <form class="row" onsubmit={addActiveExercise}>
          <input
            class="mwap-input"
            style="flex:1;min-width:200px;"
            placeholder="Exercise name (e.g., Walking Lunges, Cable Row)…"
            bind:value={activeAddTitle}
            required
          />
          <select class="mwap-input" bind:value={activeAddBucket} aria-label="Exercise section">
            <option value="optional">Bonus / Optional</option>
            <option value="primary">Primary</option>
          </select>
          <button type="submit" class="mwap-btn mwap-btn-primary">+ Add Exercise</button>
        </form>
      </section>

      {#if activeSession.optional_workouts && activeSession.optional_workouts.length > 0}
        <section class="mwap-card stack">
          <h2 style="margin:0;">Optional Bonus Workouts</h2>
          {#each activeSession.optional_workouts as w (w.workout_id)}
            {@const draft = activeLogDrafts[w.workout_id]}
            <div class="session-row">
              <div>
                <strong>{w.workout_title}</strong>
                <div class="muted">Target: {w.target_sets}×{w.target_reps} @ {w.target_weight} {w.unit || 'lb'}</div>
              </div>
              {#if draft}
                <div class="row">
                  <label class="mini-field">
                    <span>Sets</span>
                    <input type="number" min="0" class="mwap-input" bind:value={draft.sets} />
                  </label>
                  <label class="mini-field">
                    <span>Reps</span>
                    <input type="number" min="0" class="mwap-input" bind:value={draft.reps} />
                  </label>
                  <label class="mini-field">
                    <span>Weight</span>
                    <input type="number" min="0" step="2.5" class="mwap-input" bind:value={draft.weight} />
                  </label>
                  <button
                    type="button"
                    class="mwap-btn"
                    style="margin-top:1rem;"
                    onclick={() => saveActiveWorkoutLog(w, true)}
                  >
                    Save
                  </button>
                </div>
              {/if}
            </div>
          {/each}
        </section>
      {/if}

      <section class="mwap-card row" style="justify-content:space-between;">
        <a href="/schedule?session_id={encodeURIComponent(activeSession.id)}" class="mwap-btn">
          Open in Full Schedule
        </a>
        <button type="button" class="mwap-btn mwap-btn-primary" onclick={completeActiveSession}>
          Finish &amp; Mark Workout Complete
        </button>
      </section>
    </div>
  {:else if summary}
    <!-- Standard Unified Trainer / Client Dashboard -->
    <div class="stack">
      {#if !scopeStore.isTrainer && activeSession}
        <section class="mwap-card active-hero row" style="justify-content:space-between;">
          <div>
            <strong>Active Workout Ready: {activeSession.workout_title}</strong>
            <div class="muted">{activeSession.scheduled_date} · {activeSession.start_time || 'Now'}</div>
          </div>
          <div class="row">
            <a
              href="/messages?in_workout=1&session_id={encodeURIComponent(activeSession.id)}"
              class="mwap-btn"
            >
              Message Trainer
            </a>
            <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => (showFullDashboardOverride = false)}>
              Resume Active Workout
            </button>
          </div>
        </section>
      {/if}

      {#if scopeStore.isTrainer && scopeStore.selectedClient}
        <!-- Selected Client Focus Header -->
        <section class="mwap-card stack">
          <div class="row" style="justify-content:space-between;">
            <div>
              <h1 style="margin:0;">{scopeStore.selectedClient.display_name}</h1>
              <p class="muted" style="margin:0.2rem 0 0;">
                {scopeStore.selectedClient.email || 'No email'} ·
                {scopeStore.selectedClient.phone_number || 'No phone'}
                {#if scopeStore.selectedClient.preferred_gym_name}
                  · Gym: {scopeStore.selectedClient.preferred_gym_name}
                {/if}
                {#if scopeStore.selectedClient.goals}
                  · Goal: {scopeStore.selectedClient.goals}
                {/if}
              </p>
            </div>
            <div class="row">
              <button
                type="button"
                class="mwap-btn mwap-btn-primary"
                onclick={() =>
                  scopeStore.startCall(
                    scopeStore.selectedClient!.user_id,
                    scopeStore.selectedClient!.display_name,
                    `Coaching Call with ${scopeStore.selectedClient!.display_name}`
                  )}
              >
                Video Call
              </button>
            </div>
          </div>

          <form class="row" onsubmit={saveClientStatus}>
            <select class="mwap-input" bind:value={editBadge} aria-label="Client status badge">
              <option value="On Track">On Track</option>
              <option value="Needs Check-In">Needs Check-In</option>
              <option value="Form Review">Form Review</option>
              <option value="Paused">Paused</option>
            </select>
            <input
              class="mwap-input"
              style="flex:1;min-width:200px;"
              placeholder="Client status note…"
              bind:value={editNote}
            />
            <button type="submit" class="mwap-btn">Save Status</button>
            {#if statusSaved}<span class="muted">{statusSaved}</span>{/if}
          </form>

          {#if scopeStore.selectedClient.is_owner}
            <div class="share-bar row">
              <strong class="muted">Share client with another trainer:</strong>
              <select class="mwap-input" bind:value={shareTrainerId} aria-label="Trainer to share with">
                <option value="">Select trainer…</option>
                {#each scopeStore.trainers.filter((t) => t.user_id !== scopeStore.me?.user_id) as tr (tr.user_id)}
                  <option value={tr.user_id}>{tr.display_name}</option>
                {/each}
              </select>
              <button type="button" class="mwap-btn" onclick={shareClient} disabled={!shareTrainerId}>Share Access</button>
              {#each scopeStore.selectedClient.shared_with_trainer_ids ?? [] as tid (tid)}
                <span class="pill">
                  Shared: {scopeStore.trainers.find((t) => t.user_id === tid)?.display_name ?? tid}
                  <button type="button" class="x-btn" onclick={() => revokeShare(tid)}>×</button>
                </span>
              {/each}
            </div>
          {/if}
        </section>

        <!-- Trainer-Only Client Notes (Strictly Hidden From Client) -->
        {#if clientOnboardingView}
          <section class="mwap-card stack" aria-label="Client onboarding, goals, gym and health overview">
            <div class="row" style="justify-content:space-between;align-items:center;">
              <h2 style="margin:0;">Client Goals, My Gym &amp; Health Info</h2>
              {#if clientOnboardingView.onboarding}
                <span class="pill">
                  Setup: {clientOnboardingView.onboarding.completed_count}/{clientOnboardingView.onboarding.total_count}
                </span>
              {/if}
            </div>
            <div class="grid-2">
              <div class="sub-box stack">
                <strong class="mini-heading">Fitness Goals</strong>
                <p class="note-body">{clientOnboardingView.goals || 'No fitness goals shared yet.'}</p>
              </div>
              {#if clientOnboardingView.can_view_health_concerns}
                <div class="sub-box stack">
                  <div class="row" style="justify-content:space-between;">
                    <strong class="mini-heading">Health Concerns &amp; Considerations</strong>
                    <span class="pill pill-private">Private</span>
                  </div>
                  <p class="note-body">{clientOnboardingView.health_concerns || 'None reported.'}</p>
                </div>
              {/if}
            </div>
            <div class="sub-box stack">
              <div class="row" style="justify-content:space-between;">
                <strong class="mini-heading">My Gym</strong>
                <span class="pill">
                  {clientOnboardingView.gym_type === 'home'
                    ? 'Home Gym'
                    : clientOnboardingView.gym_type === 'commercial'
                      ? 'Commercial Gym'
                      : 'Gym Setup'}
                </span>
              </div>
              <p class="muted" style="margin:0;">
                {clientOnboardingView.preferred_gym_name || 'No gym name yet'}
                {#if clientOnboardingView.preferred_gym_address}
                  · {clientOnboardingView.preferred_gym_address}
                {/if}
                · {clientOnboardingView.equipment_count} equipment item(s)
              </p>
              {#if clientOnboardingView.gym_notes}
                <p class="note-body">{clientOnboardingView.gym_notes}</p>
              {/if}
              {#if clientOnboardingView.gym_media.length > 0}
                <div class="gym-media-strip">
                  {#each clientOnboardingView.gym_media as gm (gm.id)}
                    <figure class="gym-media-thumb">
                      {#if gm.kind === 'video'}
                        <video controls playsinline src="/api/media/{encodeURIComponent(gm.asset_id)}" class="gym-thumb-el">
                          <track kind="captions" />
                        </video>
                      {:else}
                        <img src="/api/media/{encodeURIComponent(gm.asset_id)}" alt={gm.caption || 'Client gym'} class="gym-thumb-el" loading="lazy" />
                      {/if}
                      {#if gm.caption}
                        <figcaption class="muted" style="font-size:0.76rem;">{gm.caption}</figcaption>
                      {/if}
                    </figure>
                  {/each}
                </div>
              {/if}
            </div>
          </section>
        {/if}

        <!-- Trainer-Only Client Notes (Strictly Hidden From Client) -->
        <section class="mwap-card stack trainer-notes-card" aria-label="Trainer-only client notes">
          <div class="row" style="justify-content:space-between;align-items:center;">
            <div class="row">
              <h2 style="margin:0;">Trainer-Only Client Notes</h2>
              <span class="pill pill-private">Trainer only — hidden from client</span>
            </div>
          </div>

          <form class="stack" onsubmit={addTrainerNote}>
            <textarea
              class="mwap-input note-textarea"
              rows="3"
              placeholder="Add a private note about {scopeStore.selectedClient.display_name} (e.g., family, pet names, upcoming trips, personal reminders)…"
              bind:value={newNoteBody}
              aria-label="New trainer-only client note"
            ></textarea>
            <div class="row" style="justify-content:space-between;">
              <label class="row" style="gap:0.4rem;cursor:pointer;">
                <input type="checkbox" bind:checked={newNotePinned} />
                <span class="muted">Pin to top</span>
              </label>
              <div class="row">
                {#if noteFeedback}
                  <span class="muted" role="status" aria-live="polite">{noteFeedback}</span>
                {/if}
                {#if noteError}
                  <span class="err-text" role="alert">{noteError}</span>
                {/if}
                <button
                  type="submit"
                  class="mwap-btn mwap-btn-primary"
                  disabled={noteSaving || !newNoteBody.trim()}
                >
                  {noteSaving ? 'Saving…' : 'Add Note'}
                </button>
              </div>
            </div>
          </form>

          {#if notesLoading}
            <p class="muted" style="margin:0;">Loading notes…</p>
          {:else if trainerNotes.length === 0}
            <p class="muted" style="margin:0;">No notes yet.</p>
          {:else}
            <div class="stack" style="gap:0.6rem;">
              {#each trainerNotes as note (note.id)}
                <article class="note-item" class:note-pinned={note.pinned}>
                  {#if editingNoteId === note.id}
                    <div class="stack" style="gap:0.5rem;">
                      <textarea
                        class="mwap-input note-textarea"
                        rows="3"
                        bind:value={editingNoteBody}
                        aria-label="Edit trainer-only client note"
                      ></textarea>
                      <div class="row" style="justify-content:space-between;">
                        <label class="row" style="gap:0.4rem;cursor:pointer;">
                          <input type="checkbox" bind:checked={editingNotePinned} />
                          <span class="muted">Pin to top</span>
                        </label>
                        <div class="row">
                          <button type="button" class="mwap-btn" onclick={cancelEditNote}>Cancel</button>
                          <button
                            type="button"
                            class="mwap-btn mwap-btn-primary"
                            disabled={noteSaving || !editingNoteBody.trim()}
                            onclick={() => saveEditNote(note)}
                          >
                            Save Changes
                          </button>
                        </div>
                      </div>
                    </div>
                  {:else}
                    <div class="row" style="justify-content:space-between;align-items:flex-start;">
                      <div class="row" style="gap:0.45rem;">
                        {#if note.pinned}
                          <span class="pill pill-live">Pinned</span>
                        {/if}
                        <span class="muted">
                          {note.author_name || 'Trainer'} · {formatNoteTimestamp(note.updated_at || note.created_at)}
                        </span>
                      </div>
                      <div class="row" style="gap:0.35rem;">
                        <button
                          type="button"
                          class="mwap-btn note-action-btn"
                          disabled={noteSaving}
                          onclick={() => togglePinNote(note)}
                        >
                          {note.pinned ? 'Unpin' : 'Pin'}
                        </button>
                        <button
                          type="button"
                          class="mwap-btn note-action-btn"
                          disabled={noteSaving}
                          onclick={() => startEditNote(note)}
                        >
                          Edit
                        </button>
                        <button
                          type="button"
                          class="mwap-btn note-action-btn note-del-btn"
                          disabled={noteSaving}
                          onclick={() => deleteTrainerNote(note)}
                        >
                          Delete
                        </button>
                      </div>
                    </div>
                    <p class="note-body">{note.body}</p>
                  {/if}
                </article>
              {/each}
            </div>
          {/if}
        </section>
      {:else if scopeStore.isTrainer}
        <!-- Trainer Aggregate / Group Dashboard Header -->
        <section class="mwap-card row" style="justify-content:space-between;">
          <h1 style="margin:0;">Dashboard</h1>
        </section>
      {:else}
        <!-- Client Assigned Trainer Status Banner -->
        <section class="mwap-card trainer-status-card" aria-label="Assigned trainer status">
          <div class="row" style="justify-content:space-between;align-items:center;gap:0.75rem;">
            <div class="row" style="gap:0.75rem;align-items:center;">
              {#if scopeStore.assignedTrainer}
                {#if scopeStore.assignedTrainer.avatar_asset_id}
                  <img
                    src="/api/media/{encodeURIComponent(scopeStore.assignedTrainer.avatar_asset_id)}"
                    alt={scopeStore.assignedTrainer.display_name}
                    class="trainer-avatar"
                  />
                {:else}
                  <span class="trainer-avatar-fallback" aria-hidden="true">
                    {scopeStore.assignedTrainer.display_name.slice(0, 1).toUpperCase()}
                  </span>
                {/if}
                <div class="stack" style="gap:0.15rem;">
                  <span class="mini-heading muted">Assigned Trainer</span>
                  <strong style="font-size:1.1rem;">{scopeStore.assignedTrainer.display_name}</strong>
                </div>
              {:else}
                <div class="stack" style="gap:0.2rem;">
                  <div class="row">
                    <span class="pill pill-pending">Matching in Progress</span>
                  </div>
                  <strong style="font-size:1.05rem;">No Trainer Assigned Yet — Setup &amp; Matching in Progress</strong>
                  <span class="muted">
                    Complete your 4-step setup below so your trainer has everything ready on day one.
                  </span>
                </div>
              {/if}
            </div>
            <a href="/messages" class="mwap-btn mwap-btn-primary">
              {scopeStore.isUnlinkedClient ? 'Pre-Match Messages' : 'Message Trainer'}
            </a>
          </div>
        </section>

        <!-- Guided Client Onboarding Task List (4 Steps) -->
        {#if scopeStore.isUnlinkedClient || (effectiveOnboarding && effectiveOnboarding.completed_count < effectiveOnboarding.total_count)}
          <section class="mwap-card stack onboarding-card" aria-label="Account setup checklist">
            <div class="row" style="justify-content:space-between;align-items:center;">
              <div>
                <h1 style="margin:0;font-size:1.3rem;">Account Setup Checklist</h1>
                <p class="muted" style="margin:0.2rem 0 0;">
                  {effectiveOnboarding?.completed_count ?? 0} of {effectiveOnboarding?.total_count ?? 4} completed
                </p>
              </div>
              <span class="pill" class:pill-live={onboardingPct === 100}>{onboardingPct}%</span>
            </div>

            <div class="progress-track" role="progressbar" aria-valuenow={effectiveOnboarding?.completed_count ?? 0} aria-valuemin={0} aria-valuemax={effectiveOnboarding?.total_count ?? 4}>
              <div class="progress-fill" style="width:{onboardingPct}%;"></div>
            </div>

            {#if onbFeedback}
              <div class="onb-status" role="status">{onbFeedback}</div>
            {/if}
            {#if onbError}
              <div class="err-text" role="alert">{onbError}</div>
            {/if}

            <!-- Step 1: Complete Your Profile -->
            <form class="step-card stack" onsubmit={(e) => saveOnboardingStep('profile', e)}>
              <div class="row" style="justify-content:space-between;">
                <strong>1. Complete Your Profile</strong>
                <span class="pill" class:pill-live={effectiveOnboarding?.profile_complete}>
                  {effectiveOnboarding?.profile_complete ? 'Completed ✓' : 'To Do'}
                </span>
              </div>
              <div class="grid-3">
                <label class="field-col">
                  <span class="muted">Display Name</span>
                  <input class="mwap-input" required placeholder="Your name" bind:value={onbName} />
                </label>
                <label class="field-col">
                  <span class="muted">Phone Number</span>
                  <input type="tel" class="mwap-input" placeholder="+1 555-0100" bind:value={onbPhone} />
                </label>
                <label class="field-col">
                  <span class="muted">Address / City</span>
                  <input class="mwap-input" placeholder="Street or city" bind:value={onbAddress} />
                </label>
              </div>
              <div class="row" style="justify-content:flex-end;">
                <button type="submit" class="mwap-btn mwap-btn-primary" disabled={onbSaving === 'profile'}>
                  {onbSaving === 'profile' ? 'Saving…' : 'Save Profile'}
                </button>
              </div>
            </form>

            <!-- Step 2: Share Your Fitness Goals (paragraph box ONLY, NO title field) -->
            <form class="step-card stack" onsubmit={(e) => saveOnboardingStep('goals', e)}>
              <div class="row" style="justify-content:space-between;">
                <strong>2. Share Your Fitness Goals</strong>
                <span class="pill" class:pill-live={effectiveOnboarding?.goals_complete}>
                  {effectiveOnboarding?.goals_complete ? 'Completed ✓' : 'To Do'}
                </span>
              </div>
              <textarea
                class="mwap-input note-textarea"
                rows="3"
                placeholder="Tell your trainer what you want to achieve, your timeline, and your preferred training style…"
                bind:value={onbGoals}
                aria-label="Fitness goals"
              ></textarea>
              <div class="row" style="justify-content:flex-end;">
                <button type="submit" class="mwap-btn mwap-btn-primary" disabled={onbSaving === 'goals' || !onbGoals.trim()}>
                  {onbSaving === 'goals' ? 'Saving…' : 'Save Goals'}
                </button>
              </div>
            </form>

            <!-- Step 3: Health Concerns & Medical Considerations + Mandatory Privacy Disclaimer -->
            <form class="step-card stack" onsubmit={(e) => saveOnboardingStep('health', e)}>
              <div class="row" style="justify-content:space-between;">
                <strong>3. Health Concerns &amp; Medical Considerations</strong>
                <span class="pill" class:pill-live={effectiveOnboarding?.health_complete}>
                  {effectiveOnboarding?.health_complete ? 'Completed ✓' : 'To Do'}
                </span>
              </div>
              <div class="disclaimer-box" role="note">
                {effectiveOnboarding?.health_disclaimer_text || HEALTH_DISCLAIMER_FALLBACK}
              </div>
              <textarea
                class="mwap-input note-textarea"
                rows="3"
                placeholder="Share injuries, surgeries, mobility limitations, or medical considerations (or type 'None')…"
                bind:value={onbHealth}
                aria-label="Health concerns and medical considerations"
              ></textarea>
              <label class="row" style="gap:0.5rem;align-items:flex-start;cursor:pointer;">
                <input type="checkbox" bind:checked={onbHealthAccepted} style="margin-top:0.2rem;" />
                <span class="muted">
                  I have read and acknowledge the Privacy Notice above.
                </span>
              </label>
              <div class="row" style="justify-content:flex-end;">
                <button type="submit" class="mwap-btn mwap-btn-primary" disabled={onbSaving === 'health' || !onbHealthAccepted}>
                  {onbSaving === 'health' ? 'Saving…' : 'Save Health Info'}
                </button>
              </div>
            </form>

            <!-- Step 4: Set Up My Gym & Equipment -->
            <div class="step-card row" style="justify-content:space-between;align-items:center;">
              <div class="stack" style="gap:0.2rem;">
                <div class="row">
                  <strong>4. Set Up My Gym &amp; Equipment</strong>
                  <span class="pill" class:pill-live={effectiveOnboarding?.gym_complete}>
                    {effectiveOnboarding?.gym_complete ? 'Completed ✓' : 'To Do'}
                  </span>
                </div>
                <span class="muted">
                  Choose Commercial or Home Gym, add your gym address, pick available equipment, and upload or record gym photos/videos.
                </span>
              </div>
              <a href="/equipment" class="mwap-btn mwap-btn-primary">Open My Gym</a>
            </div>

            {#if scopeStore.isUnlinkedClient}
              <div class="unlock-callout">
                <strong>What unlocks once you are matched with a trainer:</strong>
                <span class="muted">
                  Custom multi-week Training Programs, Scheduled Workouts &amp; Live Tracking, Guided Workout Library, Form Check feedback, and Live Video Calls.
                </span>
              </div>
            {/if}
          </section>
        {/if}
      {/if}

      {#if !scopeStore.isUnlinkedClient}
      <!-- Modular Summary Widget Grid -->
      <section class="grid-3" aria-label="Summary metrics">
        <a href="/schedule" class="mwap-card stat-card">
          <span class="muted">Scheduled Sessions</span>
          <strong>{summary.session_count}</strong>
        </a>
        <a href="/workouts" class="mwap-card stat-card">
          <span class="muted">{scopeStore.selectedClient ? 'Matched Workouts' : 'Workout Library'}</span>
          <strong>{summary.workout_count}</strong>
        </a>
        <a href="/equipment" class="mwap-card stat-card">
          <span class="muted">Equipment Items</span>
          <strong>{summary.equipment_count}</strong>
        </a>
        <a href="/messages" class="mwap-card stat-card">
          <span class="muted">Unread / Priority Alerts</span>
          <strong>{scopeStore.unreadNotificationsCount}</strong>
        </a>
        {#if scopeStore.isTrainer && scopeStore.scope.kind === 'all'}
          <div class="mwap-card stat-card">
            <span class="muted">Unlinked Clients</span>
            <strong>{scopeStore.unlinkedClients.length}</strong>
          </div>
          <a href="/schedule" class="mwap-card stat-card">
            <span class="muted">Canceled Sessions</span>
            <strong>{canceledSessions.length}</strong>
          </a>
        {/if}
      </section>

      <!-- Two-Column Modular Dashboard Widgets: Upcoming Schedule + Priority Messages/Alerts -->
      <section class="grid-2">
        <div class="mwap-card stack">
          <h2 style="margin:0;">Upcoming Workouts</h2>
          {#if upcomingSessions.length === 0}
            <p class="muted" style="margin:0;">No upcoming sessions.</p>
          {:else}
            {#each upcomingSessions as ses (ses.id)}
              <div class="session-row">
                <div>
                  <div class="row">
                    <strong>{ses.workout_title}</strong>
                    {#if ses.in_person}
                      <span class="pill pill-live">In-Person</span>
                    {/if}
                  </div>
                  <div class="muted">
                    {ses.scheduled_date}
                    {#if ses.start_time} · {ses.start_time}{/if}
                    {#if scopeStore.isTrainer && clientNames[ses.client_id]}
                      · {clientNames[ses.client_id]}
                    {/if}
                  </div>
                  {#if ses.checked_in_at}
                    <div class="muted">
                      {ses.checkin_verified ? '✓ Verified at preferred gym' : 'Checked in'}
                    </div>
                  {/if}
                </div>
                <div class="row">
                  {#if scopeStore.isTrainer && ses.status !== 'canceled'}
                    <a
                      href="/schedule?session_id={encodeURIComponent(ses.id)}&in_person=1"
                      class="mwap-btn mwap-btn-primary"
                    >
                      In-Person
                    </a>
                  {/if}
                  <a href="/schedule?session_id={encodeURIComponent(ses.id)}" class="mwap-btn">Open</a>
                  <button
                    type="button"
                    class="mwap-btn"
                    class:mwap-btn-primary={!ses.completed}
                    onclick={() => toggleComplete(ses)}
                  >
                    {ses.completed ? 'Done' : 'Complete'}
                  </button>
                </div>
              </div>
            {/each}
          {/if}
        </div>

        <div class="mwap-card stack">
          <h2 style="margin:0;">Priority Messages &amp; Alerts</h2>
          {#if priorityNotifications.length === 0}
            <p class="muted" style="margin:0;">No unread alerts.</p>
          {:else}
            {#each priorityNotifications as n (n.id)}
              <a href={n.link_url || '/messages'} class="session-row notif-row">
                <div>
                  <div class="row">
                    <strong>{n.title}</strong>
                    {#if n.priority === 'in_workout' || n.priority === 'high'}
                      <span class="pill pill-live">{n.priority}</span>
                    {/if}
                  </div>
                  <div class="muted">{n.snippet}</div>
                </div>
                <span class="muted">{n.channel || n.kind}</span>
              </a>
            {/each}
          {/if}
        </div>
      </section>

      <!-- Trainer Aggregate Feed Widgets (Recent Gym Check-Ins & Unlinked Clients) -->
      {#if scopeStore.isTrainer && (recentCheckIns.length > 0 || scopeStore.unlinkedClients.length > 0)}
        <section class="grid-2">
          {#if recentCheckIns.length > 0}
            <div class="mwap-card stack">
              <h2 style="margin:0;">Recent Gym Check-Ins</h2>
              {#each recentCheckIns as ci (ci.id)}
                <div class="session-row">
                  <div>
                    <strong>{clientNames[ci.client_id] || ci.client_id}</strong> — {ci.workout_title}
                    <div class="muted">
                      {ci.scheduled_date}
                      {#if typeof ci.checkin_distance_m === 'number'}
                        · {Math.round(ci.checkin_distance_m)}m from gym
                      {/if}
                    </div>
                  </div>
                  <span class="pill" class:pill-live={ci.checkin_verified}>
                    {ci.checkin_verified ? 'Verified' : 'Checked In'}
                  </span>
                </div>
              {/each}
            </div>
          {/if}

          {#if scopeStore.unlinkedClients.length > 0}
            <div class="mwap-card stack">
              <h2 style="margin:0;">Unlinked Clients Looking for a Trainer</h2>
              {#each scopeStore.unlinkedClients as uc (uc.user_id)}
                <div class="session-row" style="align-items:flex-start;">
                  <div class="stack" style="gap:0.25rem;">
                    <strong>{uc.display_name}</strong>
                    <div class="muted">{uc.email || uc.phone_number || 'New signup'}</div>
                    {#if uc.goals}
                      <div class="muted"><strong>Goals:</strong> {uc.goals}</div>
                    {/if}
                    {#if uc.preferred_gym_name || uc.gym_type || (uc.gym_media?.length ?? 0) > 0}
                      <div class="muted">
                        <strong>My Gym:</strong>
                        {uc.gym_type === 'home' ? 'Home Gym' : uc.gym_type === 'commercial' ? 'Commercial Gym' : 'Gym'}
                        {#if uc.preferred_gym_name} · {uc.preferred_gym_name}{/if}
                        {#if uc.equipment_count > 0} · {uc.equipment_count} equip{/if}
                        {#if (uc.gym_media?.length ?? 0) > 0} · {uc.gym_media?.length} media{/if}
                      </div>
                    {/if}
                    {#if scopeStore.isAdmin && uc.health_concerns}
                      <div class="muted"><strong>Health (Admin):</strong> {uc.health_concerns}</div>
                    {/if}
                  </div>
                  <div class="row">
                    <a href="/messages" class="mwap-btn">Intake Chat</a>
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      onclick={() => scopeStore.claimClient(uc.user_id)}
                    >
                      Claim
                    </button>
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        </section>
      {/if}
      {/if}
    </div>
  {/if}
{/if}

<style>
  .active-hero {
    border-color: var(--accent);
  }
  .pill-live {
    border-color: var(--accent);
    color: var(--accent);
  }
  .focus-panel {
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    border-radius: var(--r-md);
    padding: 0.75rem;
  }
  .stat-card {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    color: var(--text);
  }
  .stat-card strong {
    font-size: 1.75rem;
  }
  .session-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    color: var(--text);
  }
  .notif-row:hover {
    border-color: var(--accent);
    text-decoration: none;
  }
  .mini-field {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.78rem;
    width: 84px;
  }
  .share-bar {
    padding-top: 0.5rem;
    border-top: 1px solid var(--border-subtle);
  }
  .x-btn {
    border: none;
    background: transparent;
    color: var(--text);
    cursor: pointer;
    margin-left: 0.25rem;
    font-weight: 700;
  }
  .trainer-notes-card {
    border-style: dashed;
    border-color: var(--accent);
  }
  .pill-private {
    border-color: var(--accent);
    color: var(--accent);
  }
  .note-textarea {
    width: 100%;
    resize: vertical;
  }
  .note-item {
    padding: 0.75rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }
  .note-item.note-pinned {
    border-color: var(--accent);
    background: var(--surface);
  }
  .note-body {
    margin: 0;
    white-space: pre-wrap;
    word-break: break-word;
  }
  .note-action-btn {
    min-height: 30px;
    padding: 0.2rem 0.55rem;
    font-size: 0.8rem;
  }
  .note-del-btn {
    color: var(--danger);
  }
  .err-text {
    color: var(--danger);
    font-size: 0.88rem;
  }
  .trainer-status-card {
    border-color: var(--accent);
  }
  .trainer-avatar,
  .trainer-avatar-fallback {
    width: 44px;
    height: 44px;
    border-radius: 999px;
    object-fit: cover;
    flex-shrink: 0;
  }
  .trainer-avatar-fallback {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--accent);
    color: var(--accent-ink);
    font-weight: 700;
    font-size: 1.05rem;
  }
  .pill-pending {
    border-color: var(--accent);
    color: var(--accent);
  }
  .progress-track {
    width: 100%;
    height: 10px;
    border-radius: 999px;
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    overflow: hidden;
  }
  .progress-fill {
    height: 100%;
    background: var(--accent);
    transition: width 0.25s ease;
  }
  .step-card,
  .sub-box {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
  }
  .field-col {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
  }
  .mini-heading {
    font-size: 0.82rem;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }
  .disclaimer-box {
    padding: 0.65rem 0.8rem;
    border-radius: var(--r-md);
    border: 1px solid var(--accent);
    background: color-mix(in srgb, var(--accent) 8%, var(--surface));
    font-size: 0.86rem;
    line-height: 1.45;
  }
  .unlock-callout {
    padding: 0.7rem 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface);
    border: 1px dashed var(--border);
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.88rem;
  }
  .onb-status {
    color: var(--accent);
    font-weight: 600;
    font-size: 0.9rem;
  }
  .gym-media-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem;
  }
  .gym-media-thumb {
    margin: 0;
    width: 150px;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }
  .gym-thumb-el {
    width: 150px;
    height: 100px;
    object-fit: cover;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: #0d1117;
  }
</style>
