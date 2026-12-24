<script lang="ts">
  import { page } from '$app/stores';
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore } from '$lib/fitness/scope.svelte.js';
  import MediaAttachmentInput from '$lib/components/MediaAttachmentInput.svelte';

  interface SessionWorkoutItem {
    workout_id: string;
    workout_title: string;
    target_sets: number;
    target_reps: number;
    target_weight: number;
    unit?: string;
    used_prior_numbers: boolean;
    notes?: string;
    added_by_role?: string;
    added_by_user_id?: string;
    skipped?: boolean;
    skip_reason?: string;
  }

  interface ScheduledSession {
    id: string;
    program_id?: string;
    client_id: string;
    trainer_id: string;
    workout_id?: string;
    workout_title: string;
    scheduled_date: string;
    start_time?: string;
    duration_minutes?: number;
    status?: string;
    training_mode?: string;
    in_person?: boolean;
    conducted_by_trainer_id?: string;
    conducted_by_trainer_name?: string;
    in_person_started_at?: string;
    trainer_reviewed?: boolean;
    trainer_reviewed_at?: string;
    trainer_reviewed_by_name?: string;
    is_self_scheduled: boolean;
    ai_generated: boolean;
    focus_text?: string;
    focus_video_asset_id?: string;
    focus_audio_asset_id?: string;
    primary_workouts?: SessionWorkoutItem[];
    optional_workouts?: SessionWorkoutItem[];
    sets_reps?: string;
    notes?: string;
    completed: boolean;
    completed_at?: string;
    checked_in_at?: string;
    checkin_lat?: number;
    checkin_lng?: number;
    checkin_distance_m?: number;
    checkin_verified: boolean;
    canceled_reason?: string;
  }

  interface SessionWorkoutLog {
    id: string;
    session_id: string;
    client_id: string;
    workout_id: string;
    workout_title: string;
    is_optional: boolean;
    target_sets: number;
    target_reps: number;
    target_weight: number;
    recorded_sets: number;
    recorded_reps: number;
    recorded_weight: number;
    unit: string;
    used_prior_numbers: boolean;
    completed: boolean;
    skipped?: boolean;
    skip_reason?: string;
    logged_by_user_id?: string;
    logged_by_role?: string;
    added_by_role?: string;
    notes?: string;
    recorded_at: string;
  }

  interface ProgramItem {
    id: string;
    client_id: string;
    name: string;
    goal: string;
    active: boolean;
  }

  interface WorkoutOption {
    id: string;
    title: string;
    category: string;
    default_sets?: number;
    default_reps?: number;
    default_weight?: number;
    weight_unit?: string;
  }

  interface PriorHistoryResponse {
    client_id: string;
    workout_id: string;
    workout_title: string;
    used_prior_numbers: boolean;
    suggested: SessionWorkoutItem;
    history: SessionWorkoutLog[];
  }

  function todayISO(): string {
    const d = new Date();
    const y = d.getFullYear();
    const m = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${y}-${m}-${day}`;
  }

  function nextQuarterHourLocal(): string {
    const d = new Date();
    const rem = d.getMinutes() % 15;
    if (rem !== 0 || d.getSeconds() > 0) {
      d.setMinutes(d.getMinutes() + (15 - rem), 0, 0);
    }
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  }

  interface AvailableTimeSlot {
    start_time: string;
    end_time: string;
    label: string;
  }

  interface BookedWindow {
    session_id?: string;
    start_time: string;
    end_time: string;
    title?: string;
    reason: string;
  }

  interface AvailableSlotsResponse {
    date: string;
    client_id: string;
    client_name: string;
    duration_minutes: number;
    day_start: string;
    day_end: string;
    booked: BookedWindow[];
    available_slots: AvailableTimeSlot[];
  }

  const DURATION_OPTIONS = [30, 45, 60, 90, 120] as const;

  let viewMode = $state<'calendar' | 'list'>('calendar');
  let loading = $state(false);
  let statusBanner = $state('');
  let errorBanner = $state('');

  let sessions = $state<ScheduledSession[]>([]);
  let logsBySession = $state<Record<string, SessionWorkoutLog[]>>({});
  let clientNames = $state<Record<string, string>>({});
  let programs = $state<ProgramItem[]>([]);
  let workouts = $state<WorkoutOption[]>([]);

  // Calendar-first & Client Available Slots state
  const nowDate = new Date();
  let calYear = $state(nowDate.getFullYear());
  let calMonth = $state(nowDate.getMonth()); // 0-indexed
  let selectedSessionId = $state('');
  let slotDuration = $state<number>(60);
  let selectedDay = $state('');
  let slotClientId = $state('');
  let loadingSlots = $state(false);
  let slotsData = $state<AvailableSlotsResponse | null>(null);
  let slotsError = $state('');

  // Trainer Add/Edit Session form
  let showTrainerForm = $state(false);
  let editingSessionId = $state('');
  let formClientId = $state('');
  let formProgramId = $state('');
  let formTitle = $state('');
  let formDate = $state(todayISO());
  let formStartTime = $state('09:00');
  let formDuration = $state(60);
  let formFocusText = $state('');
  let formFocusVideoId = $state('');
  let formFocusAudioId = $state('');
  let formNotes = $state('');
  let formPrimary = $state<SessionWorkoutItem[]>([]);
  let formOptional = $state<SessionWorkoutItem[]>([]);
  let pickWorkoutId = $state('');
  let priorHistoryCache = $state<Record<string, PriorHistoryResponse>>({});
  let savingSession = $state(false);

  // Client Self-Scheduled / AI Generator form
  let showSelfForm = $state(false);
  let selfMode = $state<'ai' | 'trainer_approved' | 'generic'>('ai');
  let selfDate = $state(todayISO());
  let selfStartTime = $state(nextQuarterHourLocal());
  let selfDuration = $state(45);
  let selfFocusGoal = $state('');
  let selfGenericTitle = $state('');
  let selfSelectedWorkoutIds = $state<string[]>([]);
  let generatingSelf = $state(false);

  // Client Reschedule / Cancel modals (inline panels)
  let rescheduleSessionId = $state('');
  let rescheduleDate = $state('');
  let rescheduleTime = $state('');
  let rescheduleReason = $state('');
  let cancelSessionId = $state('');
  let cancelReason = $state('');
  let checkingInId = $state('');

  // Inline workout logging drafts keyed by `${sessionId}:${workoutId}`
  let logDrafts = $state<
    Record<string, { sets: number; reps: number; weight: number; unit: string; completed: boolean; notes: string }>
  >({});

  // Trainer In-Person Training Mode state
  let inPersonSessionId = $state('');
  let startingInPersonId = $state('');

  // Dynamic Add Exercise on the fly (both Trainer In-Person and Client flexible logging)
  let addExSessionId = $state('');
  let addExWorkoutId = $state('');
  let addExCustomTitle = $state('');
  let addExBucket = $state<'primary' | 'optional'>('primary');
  let addingExercise = $state(false);

  // Client Skip Exercise with Reason state keyed by `${sessionId}:${workoutId}`
  let skipTargetKey = $state('');
  let skipReasonDraft = $state('');
  let skippingKey = $state('');

  const inPersonSession = $derived(sessions.find((s) => s.id === inPersonSessionId) ?? null);

  const monthLabel = $derived(
    new Date(calYear, calMonth, 1).toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
  );

  const calendarDays = $derived.by(() => {
    const first = new Date(calYear, calMonth, 1);
    const startWeekday = first.getDay(); // 0=Sun
    const daysInMonth = new Date(calYear, calMonth + 1, 0).getDate();
    const cells: Array<{ date: string; dayNum: number; inMonth: boolean }> = [];
    for (let i = 0; i < startWeekday; i++) {
      cells.push({ date: '', dayNum: 0, inMonth: false });
    }
    for (let d = 1; d <= daysInMonth; d++) {
      const iso = `${calYear}-${String(calMonth + 1).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
      cells.push({ date: iso, dayNum: d, inMonth: true });
    }
    return cells;
  });

  const sessionsByDate = $derived.by(() => {
    const map: Record<string, ScheduledSession[]> = {};
    for (const s of sessions) {
      if (!map[s.scheduled_date]) map[s.scheduled_date] = [];
      map[s.scheduled_date].push(s);
    }
    return map;
  });

  const selectedSession = $derived(sessions.find((s) => s.id === selectedSessionId) ?? null);

  const effectiveSlotClientId = $derived.by(() => {
    if (!scopeStore.isTrainer) return scopeStore.me?.user_id || '';
    return scopeStore.selectedClientId || slotClientId || scopeStore.myClients[0]?.user_id || '';
  });

  const clientPrograms = $derived(
    programs.filter((p) => !formClientId || p.client_id === formClientId)
  );

  async function loadSchedule() {
    if (!scopeStore.authenticated) return;
    loading = true;
    errorBanner = '';
    try {
      const qs = scopeStore.scopeQueryString ? `?${scopeStore.scopeQueryString}` : '';
      const [schedRes, prgRes, wktRes] = await Promise.all([
        apiFetch<{
          sessions: ScheduledSession[];
          logs_by_session?: Record<string, SessionWorkoutLog[]>;
          client_names?: Record<string, string>;
        }>(`/api/fitness/schedule${qs}`),
        apiFetch<{ programs: ProgramItem[] }>(`/api/fitness/programs${qs}`).catch(() => ({ programs: [] })),
        apiFetch<{ workouts: WorkoutOption[] }>('/api/fitness/workouts').catch(() => ({ workouts: [] }))
      ]);
      sessions = schedRes.sessions ?? [];
      logsBySession = schedRes.logs_by_session ?? {};
      clientNames = schedRes.client_names ?? {};
      programs = prgRes.programs ?? [];
      workouts = wktRes.workouts ?? [];

      // Honor ?session_id=... deep link (e.g., from Dashboard Active Workout auto-launch or In-Person link).
      const qSession = $page.url.searchParams.get('session_id');
      if (qSession && sessions.some((s) => s.id === qSession)) {
        selectedSessionId = qSession;
        if ($page.url.searchParams.get('in_person') === '1' && scopeStore.isTrainer && !inPersonSessionId) {
          const target = sessions.find((s) => s.id === qSession);
          if (target && target.status !== 'canceled') {
            void startInPersonTraining(target);
          }
        }
      } else if (selectedSessionId && !sessions.some((s) => s.id === selectedSessionId)) {
        selectedSessionId = '';
      }
      if (inPersonSessionId && !sessions.some((s) => s.id === inPersonSessionId)) {
        inPersonSessionId = '';
      }
      seedLogDrafts();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to load schedule';
    } finally {
      loading = false;
    }
  }

  function seedLogDrafts() {
    const next = { ...logDrafts };
    for (const ses of sessions) {
      const logs = logsBySession[ses.id] ?? [];
      const allItems = [...(ses.primary_workouts ?? []), ...(ses.optional_workouts ?? [])];
      for (const item of allItems) {
        const key = `${ses.id}:${item.workout_id}`;
        const existing = logs.find((l) => l.workout_id === item.workout_id);
        if (!next[key]) {
          next[key] = {
            sets: existing ? existing.recorded_sets : item.target_sets || 3,
            reps: existing ? existing.recorded_reps : item.target_reps || 10,
            weight: existing ? existing.recorded_weight : item.target_weight || 0,
            unit: existing?.unit || item.unit || 'lb',
            completed: existing ? existing.completed : false,
            notes: existing?.notes || ''
          };
        }
      }
    }
    logDrafts = next;
  }

  async function loadAvailableSlots(dateStr: string, durationMin: number, clientId: string) {
    if (!dateStr || !scopeStore.authenticated) return;
    if (scopeStore.isTrainer && !clientId) {
      slotsData = null;
      return;
    }
    loadingSlots = true;
    slotsError = '';
    try {
      const qs = new URLSearchParams({
        date: dateStr,
        duration_minutes: String(durationMin)
      });
      if (clientId) qs.set('client_id', clientId);
      slotsData = await apiFetch<AvailableSlotsResponse>(
        `/api/fitness/schedule/available-slots?${qs.toString()}`
      );
    } catch (err) {
      slotsError = err instanceof Error ? err.message : 'Unable to load available time slots';
      slotsData = null;
    } finally {
      loadingSlots = false;
    }
  }

  function selectCalendarDay(dateStr: string) {
    if (!dateStr) return;
    if (selectedDay === dateStr) {
      selectedDay = '';
      slotsData = null;
      return;
    }
    selectedDay = dateStr;
    void loadAvailableSlots(dateStr, slotDuration, effectiveSlotClientId);
  }

  function pickAvailableSlot(slot: AvailableTimeSlot) {
    if (!selectedDay) return;
    if (scopeStore.isTrainer) {
      openNewTrainerSession({
        date: selectedDay,
        startTime: slot.start_time,
        duration: slotDuration,
        clientId: effectiveSlotClientId
      });
    } else {
      selfDate = selectedDay;
      selfStartTime = slot.start_time;
      selfDuration = slotDuration;
      showSelfForm = true;
      errorBanner = '';
    }
  }

  function openNewTrainerSession(prefill?: {
    date?: string;
    startTime?: string;
    duration?: number;
    clientId?: string;
  }) {
    editingSessionId = '';
    formClientId = prefill?.clientId || scopeStore.effectiveClientId || scopeStore.myClients[0]?.user_id || '';
    const matching = programs.filter((p) => !formClientId || p.client_id === formClientId);
    formProgramId = matching[0]?.id ?? '';
    formTitle = '';
    formDate = prefill?.date || selectedDay || todayISO();
    formStartTime = prefill?.startTime || '09:00';
    formDuration = prefill?.duration || slotDuration || 60;
    formFocusText = '';
    formFocusVideoId = '';
    formFocusAudioId = '';
    formNotes = '';
    formPrimary = [];
    formOptional = [];
    pickWorkoutId = workouts[0]?.id ?? '';
    showTrainerForm = true;
    errorBanner = '';
  }

  function openEditTrainerSession(ses: ScheduledSession) {
    editingSessionId = ses.id;
    formClientId = ses.client_id;
    formProgramId = ses.program_id || '';
    formTitle = ses.workout_title;
    formDate = ses.scheduled_date;
    formStartTime = ses.start_time || '09:00';
    formDuration = ses.duration_minutes || 60;
    formFocusText = ses.focus_text || '';
    formFocusVideoId = ses.focus_video_asset_id || '';
    formFocusAudioId = ses.focus_audio_asset_id || '';
    formNotes = ses.notes || '';
    formPrimary = (ses.primary_workouts ?? []).map((w) => ({ ...w }));
    formOptional = (ses.optional_workouts ?? []).map((w) => ({ ...w }));
    pickWorkoutId = workouts[0]?.id ?? '';
    showTrainerForm = true;
    errorBanner = '';
  }

  async function addWorkoutToForm(bucket: 'primary' | 'optional') {
    if (!pickWorkoutId) return;
    const cid = formClientId || scopeStore.effectiveClientId;
    let item: SessionWorkoutItem;
    const wkt = workouts.find((w) => w.id === pickWorkoutId);
    try {
      const qs = new URLSearchParams({ workout_id: pickWorkoutId });
      if (cid) qs.set('client_id', cid);
      const hist = await apiFetch<PriorHistoryResponse>(`/api/fitness/schedule/prior-history?${qs.toString()}`);
      priorHistoryCache = { ...priorHistoryCache, [`${cid}:${pickWorkoutId}`]: hist };
      item = { ...hist.suggested };
    } catch {
      item = {
        workout_id: pickWorkoutId,
        workout_title: wkt?.title ?? pickWorkoutId,
        target_sets: wkt?.default_sets ?? 3,
        target_reps: wkt?.default_reps ?? 10,
        target_weight: wkt?.default_weight ?? 0,
        unit: wkt?.weight_unit ?? 'lb',
        used_prior_numbers: false
      };
    }
    if (bucket === 'primary') {
      formPrimary = [...formPrimary, item];
    } else {
      formOptional = [...formOptional, item];
    }
  }

  function removeFormWorkout(bucket: 'primary' | 'optional', idx: number) {
    if (bucket === 'primary') {
      formPrimary = formPrimary.filter((_, i) => i !== idx);
    } else {
      formOptional = formOptional.filter((_, i) => i !== idx);
    }
  }

  async function saveTrainerSession(e: SubmitEvent) {
    e.preventDefault();
    errorBanner = '';
    statusBanner = '';
    if (!formProgramId) {
      errorBanner = 'Trainer-created sessions must link to a Program.';
      return;
    }
    if (!formFocusText.trim() && !formFocusVideoId.trim() && !formFocusAudioId.trim()) {
      errorBanner = 'A Focus Brief (text paragraph, focus video, or focus audio) is required.';
      return;
    }
    savingSession = true;
    try {
      const payload = {
        client_id: formClientId,
        program_id: formProgramId,
        workout_title: formTitle.trim() || formPrimary[0]?.workout_title || 'Training Session',
        scheduled_date: formDate,
        start_time: formStartTime,
        duration_minutes: Number(formDuration) || 60,
        focus_text: formFocusText.trim(),
        focus_video_asset_id: formFocusVideoId.trim(),
        focus_audio_asset_id: formFocusAudioId.trim(),
        primary_workouts: formPrimary,
        optional_workouts: formOptional,
        notes: formNotes.trim()
      };
      if (editingSessionId) {
        await apiFetch(`/api/fitness/schedule/${encodeURIComponent(editingSessionId)}`, {
          method: 'PUT',
          body: JSON.stringify(payload)
        });
        statusBanner = 'Session updated.';
      } else {
        const created = await apiFetch<ScheduledSession>('/api/fitness/schedule', {
          method: 'POST',
          body: JSON.stringify(payload)
        });
        selectedSessionId = created.id;
        statusBanner = 'Program-linked session scheduled.';
      }
      showTrainerForm = false;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to save session';
    } finally {
      savingSession = false;
    }
  }

  async function deleteSession(ses: ScheduledSession) {
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, { method: 'DELETE' });
      statusBanner = 'Session deleted.';
      if (selectedSessionId === ses.id) selectedSessionId = '';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Unable to delete session';
    }
  }

  function openSelfScheduleForm() {
    selfDate = todayISO();
    selfStartTime = nextQuarterHourLocal();
    selfDuration = 45;
    selfFocusGoal = '';
    selfGenericTitle = '';
    selfSelectedWorkoutIds = [];
    selfMode = 'ai';
    showSelfForm = true;
    errorBanner = '';
  }

  function toggleSelfWorkout(id: string) {
    if (selfSelectedWorkoutIds.includes(id)) {
      selfSelectedWorkoutIds = selfSelectedWorkoutIds.filter((w) => w !== id);
    } else {
      selfSelectedWorkoutIds = [...selfSelectedWorkoutIds, id];
    }
  }

  async function submitSelfSchedule(e: SubmitEvent) {
    e.preventDefault();
    generatingSelf = true;
    errorBanner = '';
    statusBanner = '';
    try {
      const res = await apiFetch<{ session: ScheduledSession }>('/api/fitness/schedule/ai-generate', {
        method: 'POST',
        body: JSON.stringify({
          mode: selfMode,
          scheduled_date: selfDate,
          start_time: selfStartTime,
          duration_minutes: Number(selfDuration) || 45,
          focus_goal: selfFocusGoal.trim(),
          generic_title: selfGenericTitle.trim(),
          workout_ids: selfSelectedWorkoutIds,
          save: true
        })
      });
      showSelfForm = false;
      if (res.session?.id) selectedSessionId = res.session.id;
      statusBanner =
        selfMode === 'ai'
          ? 'AI workout plan generated and added to your schedule.'
          : 'Self-scheduled session added.';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to create self-scheduled workout';
    } finally {
      generatingSelf = false;
    }
  }

  async function checkInWithGPS(ses: ScheduledSession) {
    checkingInId = ses.id;
    errorBanner = '';
    statusBanner = '';
    const sendCheckIn = async (lat?: number, lng?: number) => {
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
        }>(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/checkin`, {
          method: 'POST',
          body: JSON.stringify(body)
        });
        if (res.at_preferred_gym) {
          statusBanner = `Checked in & verified at ${res.preferred_gym_name || 'your preferred gym'} (${Math.round(res.distance_meters ?? 0)}m away).`;
        } else if (typeof res.distance_meters === 'number') {
          statusBanner = `Checked in (${Math.round(res.distance_meters)}m from preferred gym).`;
        } else {
          statusBanner = 'Checked in! Ready to log reps and weights.';
        }
        await loadSchedule();
      } catch (err) {
        errorBanner = err instanceof Error ? err.message : 'Check-in failed';
      } finally {
        checkingInId = '';
      }
    };

    if (typeof navigator !== 'undefined' && 'geolocation' in navigator) {
      navigator.geolocation.getCurrentPosition(
        (pos) => void sendCheckIn(pos.coords.latitude, pos.coords.longitude),
        () => void sendCheckIn(),
        { enableHighAccuracy: true, timeout: 6000 }
      );
    } else {
      await sendCheckIn();
    }
  }

  async function saveWorkoutLog(ses: ScheduledSession, item: SessionWorkoutItem, isOptional: boolean) {
    const key = `${ses.id}:${item.workout_id}`;
    const draft = logDrafts[key];
    if (!draft) return;
    errorBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/logs`, {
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
      statusBanner = `Logged ${item.workout_title}: ${draft.sets}×${draft.reps} @ ${draft.weight} ${draft.unit}.`;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to save workout log';
    }
  }

  async function toggleSessionComplete(ses: ScheduledSession) {
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({ completed: !ses.completed })
      });
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to update session status';
    }
  }

  async function toggleSessionReviewed(ses: ScheduledSession) {
    errorBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/review`, {
        method: 'POST',
        body: JSON.stringify({ reviewed: !ses.trainer_reviewed })
      });
      statusBanner = ses.trainer_reviewed ? 'Review flag cleared.' : 'Marked reviewed.';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to update review status';
    }
  }

  async function quickCompleteExercise(ses: ScheduledSession, item: SessionWorkoutItem, isOptional: boolean) {
    errorBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/logs`, {
        method: 'POST',
        body: JSON.stringify({
          workout_id: item.workout_id,
          workout_title: item.workout_title,
          is_optional: isOptional,
          target_sets: item.target_sets,
          target_reps: item.target_reps,
          target_weight: item.target_weight,
          recorded_sets: item.target_sets,
          recorded_reps: item.target_reps,
          recorded_weight: item.target_weight,
          unit: item.unit || 'lb',
          used_prior_numbers: item.used_prior_numbers,
          completed: true
        })
      });
      statusBanner = `Completed ${item.workout_title}.`;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to complete workout';
    }
  }

  function effectiveAddedByRole(ses: ScheduledSession, item: SessionWorkoutItem): 'trainer' | 'client' {
    if (item.added_by_role === 'client') return 'client';
    if (item.added_by_role === 'trainer') return 'trainer';
    return ses.is_self_scheduled ? 'client' : 'trainer';
  }

  function canRemoveExercise(ses: ScheduledSession, item: SessionWorkoutItem): boolean {
    if (scopeStore.isTrainer) return true;
    return effectiveAddedByRole(ses, item) === 'client';
  }

  async function startInPersonTraining(ses: ScheduledSession) {
    if (!scopeStore.isTrainer || ses.status === 'canceled') return;
    startingInPersonId = ses.id;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/in-person/start`, {
        method: 'POST'
      });
      inPersonSessionId = ses.id;
      selectedSessionId = ses.id;
      addExSessionId = ses.id;
      addExWorkoutId = workouts[0]?.id ?? '';
      statusBanner = `In-Person Training Mode active for ${clientNames[ses.client_id] || 'client'}.`;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Unable to start in-person training mode';
    } finally {
      startingInPersonId = '';
    }
  }

  async function completeInPersonSession(ses: ScheduledSession) {
    errorBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({ completed: true, in_person: true })
      });
      statusBanner = `Completed in-person session "${ses.workout_title}"!`;
      inPersonSessionId = '';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to complete in-person session';
    }
  }

  function openAddExercisePanel(ses: ScheduledSession) {
    if (addExSessionId === ses.id) {
      addExSessionId = '';
      return;
    }
    addExSessionId = ses.id;
    addExWorkoutId = workouts[0]?.id ?? '';
    addExCustomTitle = '';
    addExBucket = scopeStore.isTrainer ? 'primary' : 'optional';
  }

  async function submitAddExercise(ses: ScheduledSession, e: SubmitEvent) {
    e.preventDefault();
    const customTitle = addExCustomTitle.trim();
    if (!addExWorkoutId && !customTitle) return;
    addingExercise = true;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(ses.id)}/exercises`, {
        method: 'POST',
        body: JSON.stringify({
          workout_id: customTitle ? '' : addExWorkoutId,
          workout_title: customTitle,
          bucket: addExBucket
        })
      });
      addExCustomTitle = '';
      statusBanner = customTitle
        ? `Added "${customTitle}" to session.`
        : 'Exercise added to session.';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to add exercise';
    } finally {
      addingExercise = false;
    }
  }

  async function removeSessionExercise(ses: ScheduledSession, item: SessionWorkoutItem, bucket: 'primary' | 'optional') {
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(
        `/api/fitness/schedule/${encodeURIComponent(ses.id)}/exercises/${encodeURIComponent(item.workout_id)}?bucket=${bucket}`,
        { method: 'DELETE' }
      );
      statusBanner = `Removed "${item.workout_title}" from session.`;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Unable to remove exercise';
    }
  }

  function openSkipPrompt(ses: ScheduledSession, item: SessionWorkoutItem) {
    const key = `${ses.id}:${item.workout_id}`;
    skipTargetKey = key;
    skipReasonDraft = item.skip_reason || '';
    errorBanner = '';
  }

  async function submitSkipExercise(
    ses: ScheduledSession,
    item: SessionWorkoutItem,
    bucket: 'primary' | 'optional',
    skipped: boolean,
    reasonOverride?: string
  ) {
    const key = `${ses.id}:${item.workout_id}`;
    const reason = (reasonOverride ?? skipReasonDraft).trim();
    if (skipped && !reason) {
      errorBanner = 'Please enter a short reason for skipping this exercise.';
      return;
    }
    skippingKey = key;
    errorBanner = '';
    statusBanner = '';
    try {
      await apiFetch(
        `/api/fitness/schedule/${encodeURIComponent(ses.id)}/exercises/${encodeURIComponent(item.workout_id)}/skip`,
        {
          method: 'POST',
          body: JSON.stringify({ skipped, reason, bucket })
        }
      );
      skipTargetKey = '';
      skipReasonDraft = '';
      statusBanner = skipped
        ? `Marked "${item.workout_title}" as skipped.`
        : `Restored "${item.workout_title}".`;
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to update skip status';
    } finally {
      skippingKey = '';
    }
  }

  function startReschedule(ses: ScheduledSession) {
    rescheduleSessionId = ses.id;
    rescheduleDate = ses.scheduled_date;
    rescheduleTime = ses.start_time || '09:00';
    rescheduleReason = '';
    cancelSessionId = '';
  }

  async function submitReschedule(e: SubmitEvent) {
    e.preventDefault();
    if (!rescheduleSessionId) return;
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(rescheduleSessionId)}/reschedule`, {
        method: 'POST',
        body: JSON.stringify({
          scheduled_date: rescheduleDate,
          start_time: rescheduleTime,
          reason: rescheduleReason.trim()
        })
      });
      rescheduleSessionId = '';
      statusBanner = 'Session rescheduled and Trainer notified.';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to reschedule session';
    }
  }

  function startCancel(ses: ScheduledSession) {
    cancelSessionId = ses.id;
    cancelReason = '';
    rescheduleSessionId = '';
  }

  async function submitCancel(e: SubmitEvent) {
    e.preventDefault();
    if (!cancelSessionId) return;
    try {
      await apiFetch(`/api/fitness/schedule/${encodeURIComponent(cancelSessionId)}/cancel`, {
        method: 'POST',
        body: JSON.stringify({ reason: cancelReason.trim() })
      });
      cancelSessionId = '';
      statusBanner = 'Session marked canceled (kept on schedule) and Trainer notified.';
      await loadSchedule();
    } catch (err) {
      errorBanner = err instanceof Error ? err.message : 'Failed to cancel session';
    }
  }

  function prevMonth() {
    if (calMonth === 0) {
      calMonth = 11;
      calYear -= 1;
    } else {
      calMonth -= 1;
    }
  }

  function nextMonth() {
    if (calMonth === 11) {
      calMonth = 0;
      calYear += 1;
    } else {
      calMonth += 1;
    }
  }

  function statusLabel(st?: string): string {
    switch (st) {
      case 'in_progress':
        return 'In Progress';
      case 'completed':
        return 'Completed';
      case 'canceled':
        return 'Canceled';
      case 'rescheduled':
        return 'Rescheduled';
      default:
        return 'Scheduled';
    }
  }

  $effect(() => {
    // Re-load whenever scope or auth changes.
    void scopeStore.scopeQueryString;
    if (scopeStore.authenticated) {
      void loadSchedule();
    }
  });

  $effect(() => {
    const d = selectedDay;
    const dur = slotDuration;
    const cid = effectiveSlotClientId;
    const _sessionCount = sessions.length;
    if (scopeStore.authenticated && d && _sessionCount >= 0) {
      void loadAvailableSlots(d, dur, cid);
    }
  });
</script>

<div class="stack">
  <section class="mwap-card row" style="justify-content:space-between;">
    <h1 style="margin:0;">Schedule</h1>

    <div class="row">
      <div class="view-toggle" role="group" aria-label="Schedule view mode">
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={viewMode === 'calendar'}
          aria-pressed={viewMode === 'calendar'}
          onclick={() => (viewMode = 'calendar')}
        >
          Calendar
        </button>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={viewMode === 'list'}
          aria-pressed={viewMode === 'list'}
          onclick={() => (viewMode = 'list')}
        >
          List
        </button>
      </div>

      {#if scopeStore.isTrainer}
        <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => openNewTrainerSession()}>
          + Add Session
        </button>
      {:else}
        <button type="button" class="mwap-btn mwap-btn-primary" onclick={openSelfScheduleForm}>
          + Self Workout / AI Plan
        </button>
      {/if}
    </div>
  </section>

  {#if statusBanner}
    <div class="mwap-card banner-ok" role="status" aria-live="polite">{statusBanner}</div>
  {/if}
  {#if errorBanner}
    <div class="mwap-card banner-err" role="alert">{errorBanner}</div>
  {/if}

  <!-- Calendar-First View at Top + Session Duration Dropdown + Click-Day Client Available Slots Drawer -->
  {#if viewMode === 'calendar'}
    <section class="mwap-card stack">
      <div class="row cal-toolbar" style="justify-content:space-between;">
        <div class="row">
          <h2 style="margin:0;">{monthLabel}</h2>
          <label class="row duration-picker">
            <span class="muted">Duration</span>
            <select class="mwap-input compact-select" bind:value={slotDuration} aria-label="Session duration">
              {#each DURATION_OPTIONS as mins (mins)}
                <option value={mins}>{mins} min</option>
              {/each}
            </select>
          </label>
          {#if scopeStore.isTrainer && !scopeStore.selectedClientId && scopeStore.myClients.length > 0}
            <label class="row duration-picker">
              <span class="muted">Client Slots</span>
              <select
                class="mwap-input compact-select"
                value={effectiveSlotClientId}
                onchange={(e) => (slotClientId = (e.currentTarget as HTMLSelectElement).value)}
                aria-label="Client for available slots"
              >
                {#each scopeStore.myClients as cli (cli.user_id)}
                  <option value={cli.user_id}>{cli.display_name}</option>
                {/each}
              </select>
            </label>
          {/if}
        </div>
        <div class="row">
          <button type="button" class="mwap-btn" onclick={prevMonth}>Prev</button>
          <button
            type="button"
            class="mwap-btn"
            onclick={() => {
              const t = new Date();
              calYear = t.getFullYear();
              calMonth = t.getMonth();
            }}
          >
            Today
          </button>
          <button type="button" class="mwap-btn" onclick={nextMonth}>Next</button>
        </div>
      </div>

      <div class="cal-grid" role="grid" aria-label="Monthly workout calendar">
        {#each ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'] as dow (dow)}
          <div class="cal-dow">{dow}</div>
        {/each}
        {#each calendarDays as cell, i (cell.date || 'empty-' + i)}
          <div
            class="cal-cell"
            class:cal-empty={!cell.inMonth}
            class:cal-today={cell.date === todayISO()}
            class:cal-selected-day={cell.inMonth && selectedDay === cell.date}
          >
            {#if cell.inMonth}
              <button
                type="button"
                class="cal-day-btn"
                aria-expanded={selectedDay === cell.date}
                onclick={() => selectCalendarDay(cell.date)}
              >
                <span class="cal-day-num">{cell.dayNum}</span>
                <span class="cal-day-action">{selectedDay === cell.date ? 'Close' : 'Slots'}</span>
              </button>
              <div class="cal-chips">
                {#each sessionsByDate[cell.date] ?? [] as ses (ses.id)}
                  <button
                    type="button"
                    class="cal-chip"
                    class:chip-selected={selectedSessionId === ses.id}
                    class:chip-canceled={ses.status === 'canceled'}
                    class:chip-completed={ses.completed || ses.status === 'completed'}
                    onclick={(e) => {
                      e.stopPropagation();
                      selectedSessionId = ses.id;
                    }}
                  >
                    <span>{ses.start_time || 'All day'} {ses.workout_title}</span>
                    {#if scopeStore.isTrainer && scopeStore.scope.kind !== 'client' && clientNames[ses.client_id]}
                      <small>{clientNames[ses.client_id]}</small>
                    {/if}
                  </button>
                {/each}
              </div>
            {/if}
          </div>
        {/each}
      </div>

      <!-- Expandable Day Available Slots Drawer -->
      {#if selectedDay}
        <div class="slots-drawer stack" aria-label="Available time slots for {selectedDay}">
          <div class="row" style="justify-content:space-between;">
            <div class="row">
              <strong>Available Slots — {selectedDay}</strong>
              <span class="pill">{slotDuration} min</span>
              {#if slotsData?.client_name}
                <span class="pill">{slotsData.client_name}</span>
              {/if}
            </div>
            <button type="button" class="mwap-btn" onclick={() => (selectedDay = '')}>Close Slots</button>
          </div>

          {#if slotsError}
            <div class="banner-err" role="alert">{slotsError}</div>
          {:else if scopeStore.isTrainer && !effectiveSlotClientId}
            <p class="muted" style="margin:0;">Select a client to view available time slots.</p>
          {:else if loadingSlots && !slotsData}
            <p class="muted" style="margin:0;">Calculating available slots…</p>
          {:else if slotsData}
            {#if slotsData.booked.length > 0}
              <div class="row">
                <span class="muted">Booked:</span>
                {#each slotsData.booked as b (b.start_time + '-' + (b.session_id || b.title))}
                  <span class="pill pill-booked">
                    {b.start_time}–{b.end_time}{b.title ? ` (${b.title})` : ''}
                  </span>
                {/each}
              </div>
            {/if}

            {#if slotsData.available_slots.length === 0}
              <p class="muted" style="margin:0;">No {slotDuration}-minute openings left on {selectedDay}.</p>
            {:else}
              <div class="slots-grid">
                {#each slotsData.available_slots as slot (slot.start_time)}
                  <button
                    type="button"
                    class="mwap-btn slot-btn"
                    onclick={() => pickAvailableSlot(slot)}
                  >
                    {slot.label}
                  </button>
                {/each}
              </div>
            {/if}
          {/if}
        </div>
      {/if}
    </section>
  {/if}

  <!-- Trainer In-Person Training Mode Runner (Mobile/Tablet-Friendly) -->
  {#if scopeStore.isTrainer && inPersonSession}
    <section class="mwap-card stack in-person-runner" aria-label="In-person training runner">
      <div class="row" style="justify-content:space-between;align-items:flex-start;">
        <div>
          <div class="row">
            <span class="pill pill-inperson">In-Person Training</span>
            <span class="pill">{statusLabel(inPersonSession.status)}</span>
          </div>
          <h2 style="margin:0.35rem 0 0;">
            {clientNames[inPersonSession.client_id] || inPersonSession.client_id} — {inPersonSession.workout_title}
          </h2>
          <p class="muted" style="margin:0.2rem 0 0;">
            {inPersonSession.scheduled_date}
            {#if inPersonSession.start_time} · {inPersonSession.start_time}{/if}
            {#if inPersonSession.conducted_by_trainer_name}
              · Conducted by {inPersonSession.conducted_by_trainer_name}
            {/if}
          </p>
        </div>
        <div class="row">
          <button
            type="button"
            class="mwap-btn mwap-btn-primary runner-touch-btn"
            onclick={() => completeInPersonSession(inPersonSession)}
          >
            Finish &amp; Complete Session
          </button>
          <button type="button" class="mwap-btn runner-touch-btn" onclick={() => (inPersonSessionId = '')}>
            Exit Runner
          </button>
        </div>
      </div>

      {#if inPersonSession.focus_text}
        <div class="focus-box">
          <strong>Session Focus:</strong> {inPersonSession.focus_text}
        </div>
      {/if}

      <!-- Add Exercise On The Fly -->
      <form class="inline-panel stack" onsubmit={(e) => submitAddExercise(inPersonSession, e)}>
        <strong>Add Exercise On The Fly</strong>
        <div class="grid-3">
          <label class="field">
            <span>From Library</span>
            <select class="mwap-input runner-input" bind:value={addExWorkoutId}>
              {#each workouts as w (w.id)}
                <option value={w.id}>{w.title} ({w.category})</option>
              {/each}
            </select>
          </label>
          <label class="field">
            <span>Or Custom Exercise</span>
            <input
              class="mwap-input runner-input"
              placeholder="e.g., Cable Face Pulls"
              bind:value={addExCustomTitle}
            />
          </label>
          <label class="field">
            <span>Section</span>
            <select class="mwap-input runner-input" bind:value={addExBucket}>
              <option value="primary">Primary</option>
              <option value="optional">Optional / Bonus</option>
            </select>
          </label>
        </div>
        <div class="row">
          <button type="submit" class="mwap-btn mwap-btn-primary runner-touch-btn" disabled={addingExercise}>
            {addingExercise ? 'Adding…' : '+ Add Exercise'}
          </button>
        </div>
      </form>

      {#each [
        { label: 'Primary Exercises', bucket: 'primary' as const, items: inPersonSession.primary_workouts ?? [] },
        { label: 'Optional / Bonus Exercises', bucket: 'optional' as const, items: inPersonSession.optional_workouts ?? [] }
      ] as group (group.bucket)}
        {#if group.items.length > 0}
          <div class="stack">
            <strong class="section-kicker">{group.label}</strong>
            {#each group.items as w (w.workout_id)}
              {@const key = `${inPersonSession.id}:${w.workout_id}`}
              {@const draft = logDrafts[key]}
              <div class="workout-log-row stack" class:skipped-row={w.skipped}>
                <div class="row" style="justify-content:space-between;">
                  <div class="row">
                    <strong>{w.workout_title}</strong>
                    <span class="muted">Target: {w.target_sets}×{w.target_reps} @ {w.target_weight} {w.unit || 'lb'}</span>
                    {#if effectiveAddedByRole(inPersonSession, w) === 'client'}
                      <span class="pill">Added by Client</span>
                    {/if}
                    {#if w.skipped}
                      <span class="pill pill-warn">Skipped</span>
                    {/if}
                  </div>
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => removeSessionExercise(inPersonSession, w, group.bucket)}
                  >
                    Remove
                  </button>
                </div>
                {#if w.skipped && w.skip_reason}
                  <p class="skip-reason-text">Client skip reason: {w.skip_reason}</p>
                {/if}
                {#if draft}
                  <div class="row runner-controls">
                    <label class="mini-field">
                      <span>Sets</span>
                      <input type="number" min="0" class="mwap-input runner-input" bind:value={draft.sets} />
                    </label>
                    <label class="mini-field">
                      <span>Reps</span>
                      <input type="number" min="0" class="mwap-input runner-input" bind:value={draft.reps} />
                    </label>
                    <label class="mini-field">
                      <span>Weight ({draft.unit})</span>
                      <input type="number" min="0" step="2.5" class="mwap-input runner-input" bind:value={draft.weight} />
                    </label>
                    <label class="field" style="flex:1;min-width:150px;">
                      <span>Coach Note</span>
                      <input class="mwap-input runner-input" placeholder="Form cue or weight note…" bind:value={draft.notes} />
                    </label>
                    <label class="row" style="padding-top:1rem;">
                      <input type="checkbox" bind:checked={draft.completed} />
                      <span>Done</span>
                    </label>
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary runner-touch-btn"
                      style="margin-top:1rem;"
                      onclick={() => saveWorkoutLog(inPersonSession, w, group.bucket === 'optional')}
                    >
                      Save Set Log
                    </button>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      {/each}
    </section>
  {/if}

  <!-- Trainer Add / Edit Program-Linked Session Form -->
  {#if showTrainerForm && scopeStore.isTrainer}
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">{editingSessionId ? 'Edit Scheduled Session' : 'Add Program-Linked Session'}</h2>
        <button type="button" class="mwap-btn" onclick={() => (showTrainerForm = false)}>Close</button>
      </div>

      <form class="stack" onsubmit={saveTrainerSession}>
        <div class="grid-3">
          <label class="field">
            <span>Client</span>
            <select class="mwap-input" bind:value={formClientId} required>
              <option value="">Select client…</option>
              {#each scopeStore.myClients as cli (cli.user_id)}
                <option value={cli.user_id}>{cli.display_name}</option>
              {/each}
            </select>
          </label>

          <label class="field">
            <span>Program (Required)</span>
            <select class="mwap-input" bind:value={formProgramId} required>
              <option value="">Select program…</option>
              {#each clientPrograms as prg (prg.id)}
                <option value={prg.id}>{prg.name}</option>
              {/each}
            </select>
          </label>

          <label class="field">
            <span>Session Title</span>
            <input class="mwap-input" placeholder="e.g., Lower Body Strength" bind:value={formTitle} />
          </label>
        </div>

        {#if clientPrograms.length === 0}
          <p class="muted" style="margin:0;">
            No programs found for this client yet. Create one in <a href="/program">Program</a> first so sessions remain Program-linked.
          </p>
        {/if}

        <div class="grid-3">
          <label class="field">
            <span>Date</span>
            <input type="date" class="mwap-input" bind:value={formDate} required />
          </label>
          <label class="field">
            <span>Start Time</span>
            <input type="time" class="mwap-input" bind:value={formStartTime} required />
          </label>
          <label class="field">
            <span>Duration</span>
            <select class="mwap-input" bind:value={formDuration}>
              {#each DURATION_OPTIONS as mins (mins)}
                <option value={mins}>{mins} min</option>
              {/each}
            </select>
          </label>
        </div>

        <fieldset class="focus-fieldset stack">
          <legend>Required Trainer Focus Brief (text, video, or audio)</legend>
          <label class="field">
            <span>Focus Paragraph</span>
            <textarea
              class="mwap-input"
              rows="2"
              placeholder="Explain what the client should focus on during this session…"
              bind:value={formFocusText}
            ></textarea>
          </label>
          <div class="grid-2">
            <MediaAttachmentInput
              kind="video"
              label="Focus Video (optional)"
              bind:value={formFocusVideoId}
            />
            <MediaAttachmentInput
              kind="audio"
              label="Focus Audio (optional)"
              bind:value={formFocusAudioId}
            />
          </div>
        </fieldset>

        <!-- Workout Picker with Smart Prior-Performance Pre-Fill -->
        <div class="stack workout-builder">
          <div class="row">
            <label class="field" style="flex:1;min-width:220px;">
              <span>Add Workout (auto-fills client's prior reps &amp; weight)</span>
              <select class="mwap-input" bind:value={pickWorkoutId}>
                {#each workouts as w (w.id)}
                  <option value={w.id}>{w.title} ({w.category})</option>
                {/each}
              </select>
            </label>
            <button type="button" class="mwap-btn" onclick={() => addWorkoutToForm('primary')}>
              + Primary Workout
            </button>
            <button type="button" class="mwap-btn" onclick={() => addWorkoutToForm('optional')}>
              + Optional Workout
            </button>
          </div>

          {#if formPrimary.length > 0}
            <div class="stack">
              <h3 style="margin:0;">Primary Workouts (Must Complete)</h3>
              {#each formPrimary as item, idx (item.workout_id + '-' + idx)}
                {@const cacheKey = `${formClientId || scopeStore.effectiveClientId}:${item.workout_id}`}
                {@const hist = priorHistoryCache[cacheKey]}
                <div class="workout-edit-row stack">
                  <div class="row" style="justify-content:space-between;">
                    <div class="row">
                      <strong>{item.workout_title}</strong>
                      {#if item.used_prior_numbers}
                        <span class="pill pill-prior">Prior numbers used</span>
                      {:else}
                        <span class="pill">Default targets</span>
                      {/if}
                    </div>
                    <button type="button" class="mwap-btn" onclick={() => removeFormWorkout('primary', idx)}>
                      Remove
                    </button>
                  </div>
                  <div class="row">
                    <label class="mini-field">
                      <span>Sets</span>
                      <input type="number" min="1" class="mwap-input" bind:value={item.target_sets} />
                    </label>
                    <label class="mini-field">
                      <span>Reps</span>
                      <input type="number" min="1" class="mwap-input" bind:value={item.target_reps} />
                    </label>
                    <label class="mini-field">
                      <span>Weight</span>
                      <input type="number" min="0" step="2.5" class="mwap-input" bind:value={item.target_weight} />
                    </label>
                    <label class="mini-field">
                      <span>Unit</span>
                      <select class="mwap-input" bind:value={item.unit}>
                        <option value="lb">lb</option>
                        <option value="kg">kg</option>
                      </select>
                    </label>
                  </div>
                  {#if hist && hist.history.length > 0}
                    <details class="prior-details">
                      <summary>Inspect prior session history ({hist.history.length})</summary>
                      <ul class="history-list">
                        {#each hist.history as h (h.id)}
                          <li>
                            <strong>{new Date(h.recorded_at).toLocaleDateString()}</strong>:
                            {h.recorded_sets}×{h.recorded_reps} @ {h.recorded_weight} {h.unit}
                            {#if h.notes} — {h.notes}{/if}
                          </li>
                        {/each}
                      </ul>
                    </details>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}

          {#if formOptional.length > 0}
            <div class="stack">
              <h3 style="margin:0;">Optional Workouts (If Time Permits)</h3>
              {#each formOptional as item, idx (item.workout_id + '-opt-' + idx)}
                {@const cacheKey = `${formClientId || scopeStore.effectiveClientId}:${item.workout_id}`}
                {@const hist = priorHistoryCache[cacheKey]}
                <div class="workout-edit-row stack">
                  <div class="row" style="justify-content:space-between;">
                    <div class="row">
                      <strong>{item.workout_title}</strong>
                      {#if item.used_prior_numbers}
                        <span class="pill pill-prior">Prior numbers used</span>
                      {:else}
                        <span class="pill">Default targets</span>
                      {/if}
                    </div>
                    <button type="button" class="mwap-btn" onclick={() => removeFormWorkout('optional', idx)}>
                      Remove
                    </button>
                  </div>
                  <div class="row">
                    <label class="mini-field">
                      <span>Sets</span>
                      <input type="number" min="1" class="mwap-input" bind:value={item.target_sets} />
                    </label>
                    <label class="mini-field">
                      <span>Reps</span>
                      <input type="number" min="1" class="mwap-input" bind:value={item.target_reps} />
                    </label>
                    <label class="mini-field">
                      <span>Weight</span>
                      <input type="number" min="0" step="2.5" class="mwap-input" bind:value={item.target_weight} />
                    </label>
                  </div>
                  {#if hist && hist.history.length > 0}
                    <details class="prior-details">
                      <summary>Inspect prior session history ({hist.history.length})</summary>
                      <ul class="history-list">
                        {#each hist.history as h (h.id)}
                          <li>
                            <strong>{new Date(h.recorded_at).toLocaleDateString()}</strong>:
                            {h.recorded_sets}×{h.recorded_reps} @ {h.recorded_weight} {h.unit}
                          </li>
                        {/each}
                      </ul>
                    </details>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </div>

        <label class="field">
          <span>Session Notes</span>
          <input class="mwap-input" placeholder="Optional logistics or warm-up notes…" bind:value={formNotes} />
        </label>

        <div class="row">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingSession}>
            {savingSession ? 'Saving…' : editingSessionId ? 'Update Session' : 'Schedule Session'}
          </button>
          <button type="button" class="mwap-btn" onclick={() => (showTrainerForm = false)}>Cancel</button>
        </div>
      </form>
    </section>
  {/if}

  <!-- Client Self-Scheduled Workout & AI Plan Generator -->
  {#if showSelfForm && !scopeStore.isTrainer}
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Add Self-Scheduled Workout</h2>
        <button type="button" class="mwap-btn" onclick={() => (showSelfForm = false)}>Close</button>
      </div>
      <p class="muted" style="margin:0;">
        Defaults to today and the next closest 15-minute slot. Choose AI Workout Generation, Trainer-Approved workouts, or a generic session.
      </p>
      <form class="stack" onsubmit={submitSelfSchedule}>
        <div class="row" role="group" aria-label="Self workout mode">
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={selfMode === 'ai'}
            onclick={() => (selfMode = 'ai')}
          >
            AI Workout Generator
          </button>
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={selfMode === 'trainer_approved'}
            onclick={() => (selfMode = 'trainer_approved')}
          >
            Trainer-Approved Workouts
          </button>
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={selfMode === 'generic'}
            onclick={() => (selfMode = 'generic')}
          >
            Generic Workout
          </button>
        </div>

        <div class="grid-3">
          <label class="field">
            <span>Date</span>
            <input type="date" class="mwap-input" bind:value={selfDate} required />
          </label>
          <label class="field">
            <span>Start Time (next 15-min slot)</span>
            <input type="time" class="mwap-input" bind:value={selfStartTime} required />
          </label>
          <label class="field">
            <span>Duration (min)</span>
            <input type="number" min="15" max="180" class="mwap-input" bind:value={selfDuration} />
          </label>
        </div>

        {#if selfMode === 'generic'}
          <label class="field">
            <span>Workout Title</span>
            <input class="mwap-input" placeholder="e.g., 30-Min Mobility & Core" bind:value={selfGenericTitle} required />
          </label>
        {:else if selfMode === 'trainer_approved'}
          <div class="stack">
            <span class="muted">Select Trainer-Approved Workouts:</span>
            <div class="row">
              {#each workouts as w (w.id)}
                <button
                  type="button"
                  class="mwap-btn"
                  class:mwap-btn-primary={selfSelectedWorkoutIds.includes(w.id)}
                  onclick={() => toggleSelfWorkout(w.id)}
                >
                  {selfSelectedWorkoutIds.includes(w.id) ? '✓ ' : ''}{w.title}
                </button>
              {/each}
            </div>
          </div>
        {/if}

        <label class="field">
          <span>{selfMode === 'ai' ? 'AI Focus / Goal (optional)' : 'Session Notes'}</span>
          <input
            class="mwap-input"
            placeholder={selfMode === 'ai'
              ? 'e.g., Upper body pump with dumbbells, 45 min'
              : 'Optional notes for your session'}
            bind:value={selfFocusGoal}
          />
        </label>

        <div class="row">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={generatingSelf}>
            {generatingSelf
              ? 'Building…'
              : selfMode === 'ai'
                ? 'Generate AI Workout Plan'
                : 'Add to Schedule'}
          </button>
          <button type="button" class="mwap-btn" onclick={() => (showSelfForm = false)}>Cancel</button>
        </div>
      </form>
    </section>
  {/if}

  <!-- Active / Selected Session Detail or Full List View -->
  <section class="stack">
    {#if viewMode === 'calendar' && selectedSession}
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Selected Session</h2>
        <button type="button" class="mwap-btn" onclick={() => (selectedSessionId = '')}>Clear Selection</button>
      </div>
    {:else if viewMode === 'list'}
      <h2 style="margin:0;">Scheduled Sessions ({sessions.length})</h2>
    {/if}

    {#if loading && sessions.length === 0}
      <section class="mwap-card"><p class="muted" style="margin:0;">Loading schedule…</p></section>
    {:else if sessions.length === 0}
      <section class="mwap-card">
        <p class="muted" style="margin:0;">No sessions scheduled in this scope yet.</p>
      </section>
    {:else}
      {#each (viewMode === 'calendar' && selectedSession ? [selectedSession] : sessions) as ses (ses.id)}
        <article class="mwap-card stack session-card" class:session-canceled={ses.status === 'canceled'}>
          <div class="row" style="justify-content:space-between;align-items:flex-start;">
            <div>
              <div class="row">
                <h3 style="margin:0;">{ses.workout_title}</h3>
                <span class="pill" class:pill-warn={ses.status === 'canceled'} class:pill-ok={ses.completed || ses.status === 'completed'}>
                  {statusLabel(ses.status)}
                </span>
                {#if ses.program_id}
                  <span class="pill">Program-Linked</span>
                {/if}
                {#if ses.in_person}
                  <span class="pill pill-inperson">
                    In-Person{ses.conducted_by_trainer_name ? ` · ${ses.conducted_by_trainer_name}` : ''}
                  </span>
                {/if}
                {#if ses.trainer_reviewed}
                  <span class="pill pill-ok">
                    ✓ Reviewed{ses.trainer_reviewed_by_name ? ` by ${ses.trainer_reviewed_by_name}` : ''}
                  </span>
                {/if}
                {#if ses.ai_generated}
                  <span class="pill pill-prior">AI Plan</span>
                {:else if ses.is_self_scheduled}
                  <span class="pill">Self-Scheduled</span>
                {/if}
              </div>
              <div class="muted" style="margin-top:0.2rem;">
                {ses.scheduled_date}
                {#if ses.start_time} · {ses.start_time}{/if}
                {#if ses.duration_minutes} · {ses.duration_minutes} min{/if}
                {#if scopeStore.isTrainer && clientNames[ses.client_id]}
                  · Client: <strong>{clientNames[ses.client_id]}</strong>
                {/if}
              </div>
            </div>

            <div class="row">
              {#if !scopeStore.isTrainer}
                <a
                  href="/messages?in_workout=1&session_id={encodeURIComponent(ses.id)}"
                  class="mwap-btn mwap-btn-primary"
                >
                  Message Trainer
                </a>
                {#if ses.status !== 'canceled' && !ses.completed}
                  <button
                    type="button"
                    class="mwap-btn"
                    disabled={checkingInId === ses.id}
                    onclick={() => checkInWithGPS(ses)}
                  >
                    {checkingInId === ses.id ? 'Locating…' : ses.checked_in_at ? 'Re-Check In (GPS)' : 'Check In (GPS)'}
                  </button>
                {/if}
                {#if ses.status !== 'canceled'}
                  <button type="button" class="mwap-btn" onclick={() => startReschedule(ses)}>Reschedule</button>
                  <button type="button" class="mwap-btn" onclick={() => startCancel(ses)}>Cancel</button>
                {/if}
                {#if ses.is_self_scheduled && !ses.program_id}
                  <button type="button" class="mwap-btn" onclick={() => deleteSession(ses)}>Delete</button>
                {/if}
              {:else}
                {#if ses.status !== 'canceled' && !ses.completed}
                  <button type="button" class="mwap-btn" onclick={() => toggleSessionReviewed(ses)}>
                    {ses.trainer_reviewed ? '✓ Reviewed' : 'Mark Reviewed'}
                  </button>
                {/if}
                {#if ses.status !== 'canceled'}
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    disabled={startingInPersonId === ses.id}
                    onclick={() => startInPersonTraining(ses)}
                  >
                    {startingInPersonId === ses.id ? 'Starting…' : 'In-Person Training'}
                  </button>
                {/if}
                <button type="button" class="mwap-btn" onclick={() => openEditTrainerSession(ses)}>Edit</button>
                <button type="button" class="mwap-btn" onclick={() => deleteSession(ses)}>Delete</button>
              {/if}
              {#if ses.status !== 'canceled'}
                <button type="button" class="mwap-btn" onclick={() => toggleSessionComplete(ses)}>
                  {ses.completed ? 'Reopen' : 'Mark Complete'}
                </button>
              {/if}
            </div>
          </div>

          <!-- GPS Check-in Verification Status -->
          {#if ses.checked_in_at}
            <div class="checkin-bar row">
              <span class="pill" class:pill-ok={ses.checkin_verified}>
                {ses.checkin_verified ? 'Verified at Preferred Gym' : 'Checked In'}
              </span>
              <span class="muted">
                {new Date(ses.checked_in_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}
                {#if typeof ses.checkin_distance_m === 'number'}
                  · {Math.round(ses.checkin_distance_m)}m from preferred gym
                {/if}
              </span>
            </div>
          {/if}

          {#if ses.status === 'canceled' && ses.canceled_reason}
            <p class="muted" style="margin:0;">Canceled reason: {ses.canceled_reason}</p>
          {/if}

          <!-- Required Trainer Focus Brief -->
          {#if ses.focus_text || ses.focus_video_asset_id || ses.focus_audio_asset_id}
            <div class="focus-box stack">
              <strong>Trainer Focus Brief</strong>
              {#if ses.focus_text}
                <p style="margin:0;">{ses.focus_text}</p>
              {/if}
              {#if ses.focus_video_asset_id}
                <div class="stack" style="gap:0.25rem;">
                  <span class="muted">Focus Video</span>
                  <video
                    controls
                    playsinline
                    src="/api/media/{encodeURIComponent(ses.focus_video_asset_id)}"
                    style="width:100%;max-width:440px;max-height:240px;border-radius:var(--r-md);background:#0d1117;"
                  >
                    <track kind="captions" />
                  </video>
                </div>
              {/if}
              {#if ses.focus_audio_asset_id}
                <div class="stack" style="gap:0.25rem;">
                  <span class="muted">Focus Audio</span>
                  <audio
                    controls
                    src="/api/media/{encodeURIComponent(ses.focus_audio_asset_id)}"
                    style="width:100%;max-width:440px;height:38px;"
                  ></audio>
                </div>
              {/if}
            </div>
          {/if}

          <!-- Inline Reschedule Form -->
          {#if rescheduleSessionId === ses.id}
            <form class="inline-panel stack" onsubmit={submitReschedule}>
              <strong>Reschedule Session</strong>
              <div class="grid-3">
                <label class="field">
                  <span>New Date</span>
                  <input type="date" class="mwap-input" bind:value={rescheduleDate} required />
                </label>
                <label class="field">
                  <span>New Time</span>
                  <input type="time" class="mwap-input" bind:value={rescheduleTime} required />
                </label>
                <label class="field">
                  <span>Reason (optional)</span>
                  <input class="mwap-input" placeholder="e.g., Conflict with work" bind:value={rescheduleReason} />
                </label>
              </div>
              <div class="row">
                <button type="submit" class="mwap-btn mwap-btn-primary">Confirm Reschedule</button>
                <button type="button" class="mwap-btn" onclick={() => (rescheduleSessionId = '')}>Close</button>
              </div>
            </form>
          {/if}

          <!-- Inline Cancel Form -->
          {#if cancelSessionId === ses.id}
            <form class="inline-panel stack" onsubmit={submitCancel}>
              <strong>Cancel Session (Stays on Schedule &amp; Notifies Trainer)</strong>
              <label class="field">
                <span>Reason (optional)</span>
                <input class="mwap-input" placeholder="Let your trainer know why…" bind:value={cancelReason} />
              </label>
              <div class="row">
                <button type="submit" class="mwap-btn mwap-btn-primary">Confirm Cancel</button>
                <button type="button" class="mwap-btn" onclick={() => (cancelSessionId = '')}>Keep Session</button>
              </div>
            </form>
          {/if}

          <!-- Add Exercise On The Fly (Client Flexible Logging & Trainer Quick-Add) -->
          {#if ses.status !== 'canceled'}
            <div class="row" style="justify-content:flex-end;">
              <button type="button" class="mwap-btn" onclick={() => openAddExercisePanel(ses)}>
                {addExSessionId === ses.id ? 'Close Add Exercise' : '+ Add Exercise'}
              </button>
            </div>
            {#if addExSessionId === ses.id}
              <form class="inline-panel stack" onsubmit={(e) => submitAddExercise(ses, e)}>
                <strong>Add Exercise to Session</strong>
                <div class="grid-3">
                  <label class="field">
                    <span>From Library</span>
                    <select class="mwap-input" bind:value={addExWorkoutId}>
                      {#each workouts as wk (wk.id)}
                        <option value={wk.id}>{wk.title} ({wk.category})</option>
                      {/each}
                    </select>
                  </label>
                  <label class="field">
                    <span>Or Custom Exercise</span>
                    <input
                      class="mwap-input"
                      placeholder="e.g., Walking Lunges"
                      bind:value={addExCustomTitle}
                    />
                  </label>
                  <label class="field">
                    <span>Section</span>
                    <select class="mwap-input" bind:value={addExBucket}>
                      <option value="primary">Primary</option>
                      <option value="optional">Optional / Bonus</option>
                    </select>
                  </label>
                </div>
                <div class="row">
                  <button type="submit" class="mwap-btn mwap-btn-primary" disabled={addingExercise}>
                    {addingExercise ? 'Adding…' : 'Add Exercise'}
                  </button>
                </div>
              </form>
            {/if}
          {/if}

          <!-- Primary Workouts + Actuals Logging -->
          {#if ses.primary_workouts && ses.primary_workouts.length > 0}
            <div class="stack">
              <strong class="section-kicker">Primary Workouts</strong>
              {#each ses.primary_workouts as w (w.workout_id)}
                {@const key = `${ses.id}:${w.workout_id}`}
                {@const draft = logDrafts[key]}
                <div class="workout-log-row stack" class:skipped-row={w.skipped}>
                  <div class="row" style="justify-content:space-between;">
                    <div class="row">
                      <strong>{w.workout_title}</strong>
                      <span class="muted">Target: {w.target_sets}×{w.target_reps} @ {w.target_weight} {w.unit || 'lb'}</span>
                      {#if w.used_prior_numbers}
                        <span class="pill pill-prior">Prior numbers used</span>
                      {/if}
                      {#if effectiveAddedByRole(ses, w) === 'client'}
                        <span class="pill">Added by Client</span>
                      {:else}
                        <span class="pill">Trainer Assigned</span>
                      {/if}
                      {#if w.skipped}
                        <span class="pill pill-warn">Skipped</span>
                      {/if}
                    </div>
                    {#if ses.status !== 'canceled'}
                      <div class="row">
                        {#if !scopeStore.isTrainer}
                          {#if !w.skipped}
                            <button
                              type="button"
                              class="mwap-btn mwap-btn-primary"
                              onclick={() => quickCompleteExercise(ses, w, false)}
                            >
                              Complete
                            </button>
                          {/if}
                          {#if w.skipped}
                            <button
                              type="button"
                              class="mwap-btn"
                              disabled={skippingKey === key}
                              onclick={() => submitSkipExercise(ses, w, 'primary', false, '')}
                            >
                              Undo Skip
                            </button>
                          {:else}
                            <button type="button" class="mwap-btn" onclick={() => openSkipPrompt(ses, w)}>
                              Skip
                            </button>
                          {/if}
                        {/if}
                        {#if canRemoveExercise(ses, w)}
                          <button
                            type="button"
                            class="mwap-btn"
                            onclick={() => removeSessionExercise(ses, w, 'primary')}
                          >
                            Remove
                          </button>
                        {/if}
                      </div>
                    {/if}
                  </div>
                  {#if w.skipped && w.skip_reason}
                    <p class="skip-reason-text">Skip reason: {w.skip_reason}</p>
                  {/if}
                  {#if skipTargetKey === key}
                    <form
                      class="inline-panel stack"
                      onsubmit={(e) => {
                        e.preventDefault();
                        void submitSkipExercise(ses, w, 'primary', true);
                      }}
                    >
                      <label class="field">
                        <span>Reason for skipping {w.workout_title}</span>
                        <input
                          class="mwap-input"
                          required
                          placeholder="e.g., Squat rack busy, knee discomfort…"
                          bind:value={skipReasonDraft}
                        />
                      </label>
                      <div class="row">
                        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={skippingKey === key}>
                          {skippingKey === key ? 'Saving…' : 'Confirm Skip'}
                        </button>
                        <button type="button" class="mwap-btn" onclick={() => (skipTargetKey = '')}>Cancel</button>
                      </div>
                    </form>
                  {/if}
                  {#if draft && ses.status !== 'canceled' && !w.skipped}
                    <div class="row">
                      <label class="mini-field">
                        <span>Actual Sets</span>
                        <input type="number" min="0" class="mwap-input" bind:value={draft.sets} />
                      </label>
                      <label class="mini-field">
                        <span>Actual Reps</span>
                        <input type="number" min="0" class="mwap-input" bind:value={draft.reps} />
                      </label>
                      <label class="mini-field">
                        <span>Weight ({draft.unit})</span>
                        <input type="number" min="0" step="2.5" class="mwap-input" bind:value={draft.weight} />
                      </label>
                      <label class="row" style="padding-top:1rem;">
                        <input type="checkbox" bind:checked={draft.completed} />
                        <span>Done</span>
                      </label>
                      <button
                        type="button"
                        class="mwap-btn"
                        style="margin-top:1rem;"
                        onclick={() => saveWorkoutLog(ses, w, false)}
                      >
                        Save Log
                      </button>
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}

          <!-- Optional Workouts -->
          {#if ses.optional_workouts && ses.optional_workouts.length > 0}
            <div class="stack">
              <strong class="section-kicker">Optional Workouts (Bonus)</strong>
              {#each ses.optional_workouts as w (w.workout_id)}
                {@const key = `${ses.id}:${w.workout_id}`}
                {@const draft = logDrafts[key]}
                <div class="workout-log-row stack" class:skipped-row={w.skipped}>
                  <div class="row" style="justify-content:space-between;">
                    <div class="row">
                      <strong>{w.workout_title}</strong>
                      <span class="muted">Target: {w.target_sets}×{w.target_reps} @ {w.target_weight} {w.unit || 'lb'}</span>
                      {#if w.used_prior_numbers}
                        <span class="pill pill-prior">Prior numbers used</span>
                      {/if}
                      {#if effectiveAddedByRole(ses, w) === 'client'}
                        <span class="pill">Added by Client</span>
                      {:else}
                        <span class="pill">Trainer Assigned</span>
                      {/if}
                      {#if w.skipped}
                        <span class="pill pill-warn">Skipped</span>
                      {/if}
                    </div>
                    {#if ses.status !== 'canceled'}
                      <div class="row">
                        {#if !scopeStore.isTrainer}
                          {#if !w.skipped}
                            <button
                              type="button"
                              class="mwap-btn mwap-btn-primary"
                              onclick={() => quickCompleteExercise(ses, w, false)}
                            >
                              Complete
                            </button>
                          {/if}
                          {#if w.skipped}
                            <button
                              type="button"
                              class="mwap-btn"
                              disabled={skippingKey === key}
                              onclick={() => submitSkipExercise(ses, w, 'optional', false, '')}
                            >
                              Undo Skip
                            </button>
                          {:else}
                            <button type="button" class="mwap-btn" onclick={() => openSkipPrompt(ses, w)}>
                              Skip
                            </button>
                          {/if}
                        {/if}
                        {#if canRemoveExercise(ses, w)}
                          <button
                            type="button"
                            class="mwap-btn"
                            onclick={() => removeSessionExercise(ses, w, 'optional')}
                          >
                            Remove
                          </button>
                        {/if}
                      </div>
                    {/if}
                  </div>
                  {#if w.skipped && w.skip_reason}
                    <p class="skip-reason-text">Skip reason: {w.skip_reason}</p>
                  {/if}
                  {#if skipTargetKey === key}
                    <form
                      class="inline-panel stack"
                      onsubmit={(e) => {
                        e.preventDefault();
                        void submitSkipExercise(ses, w, 'optional', true);
                      }}
                    >
                      <label class="field">
                        <span>Reason for skipping {w.workout_title}</span>
                        <input
                          class="mwap-input"
                          required
                          placeholder="e.g., Ran out of time, equipment busy…"
                          bind:value={skipReasonDraft}
                        />
                      </label>
                      <div class="row">
                        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={skippingKey === key}>
                          {skippingKey === key ? 'Saving…' : 'Confirm Skip'}
                        </button>
                        <button type="button" class="mwap-btn" onclick={() => (skipTargetKey = '')}>Cancel</button>
                      </div>
                    </form>
                  {/if}
                  {#if draft && ses.status !== 'canceled' && !w.skipped}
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
                        <span>Weight ({draft.unit})</span>
                        <input type="number" min="0" step="2.5" class="mwap-input" bind:value={draft.weight} />
                      </label>
                      <label class="row" style="padding-top:1rem;">
                        <input type="checkbox" bind:checked={draft.completed} />
                        <span>Done</span>
                      </label>
                      <button
                        type="button"
                        class="mwap-btn"
                        style="margin-top:1rem;"
                        onclick={() => saveWorkoutLog(ses, w, true)}
                      >
                        Save Log
                      </button>
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </article>
      {/each}
    {/if}
  </section>
</div>

<style>
  .view-toggle {
    display: inline-flex;
    gap: 0.35rem;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
  }
  .mini-field {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    font-size: 0.78rem;
    width: 96px;
  }
  .focus-fieldset {
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    padding: 0.85rem;
    margin: 0;
  }
  .focus-fieldset legend {
    font-weight: 600;
    padding: 0 0.35rem;
  }
  .workout-builder,
  .workout-edit-row,
  .workout-log-row,
  .focus-box,
  .inline-panel {
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
    border-radius: var(--r-md);
    padding: 0.75rem;
  }
  .pill-prior {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-ok {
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
  .cal-grid {
    display: grid;
    grid-template-columns: repeat(7, minmax(0, 1fr));
    gap: 0.4rem;
  }
  .cal-dow {
    font-size: 0.78rem;
    font-weight: 700;
    text-align: center;
    color: var(--text-muted);
    padding-bottom: 0.25rem;
  }
  .cal-cell {
    min-height: 92px;
    padding: 0.35rem;
    border-radius: var(--r-md);
    border: 1px solid var(--border-subtle);
    background: var(--surface-2);
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }
  .cal-empty {
    background: transparent;
    border-color: transparent;
  }
  .cal-today {
    border-color: var(--accent);
  }
  .cal-selected-day {
    border-color: var(--accent);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent) 25%, transparent);
  }
  .cal-toolbar {
    flex-wrap: wrap;
    gap: 0.6rem;
  }
  .duration-picker {
    gap: 0.4rem;
    font-size: 0.85rem;
  }
  .compact-select {
    width: auto;
    min-width: 108px;
    padding: 0.3rem 0.6rem;
  }
  .cal-day-btn {
    display: flex;
    align-items: center;
    justify-content: space-between;
    width: 100%;
    padding: 0.1rem 0.2rem;
    border: none;
    border-radius: 6px;
    background: transparent;
    color: var(--text);
    cursor: pointer;
    text-align: left;
  }
  .cal-day-btn:hover {
    background: color-mix(in srgb, var(--accent) 12%, transparent);
  }
  .cal-day-action {
    font-size: 0.68rem;
    color: var(--accent);
    font-weight: 600;
  }
  .slots-drawer {
    padding: 0.85rem 1rem;
    border-radius: var(--r-md);
    border: 1px solid var(--accent);
    background: var(--surface-2);
    gap: 0.65rem;
  }
  .slots-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
    gap: 0.45rem;
  }
  .slot-btn {
    justify-content: center;
    font-size: 0.84rem;
    background: var(--surface);
  }
  .slot-btn:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-booked {
    border-color: var(--danger);
    color: var(--danger);
  }
  .cal-day-num {
    font-size: 0.78rem;
    font-weight: 700;
  }
  .cal-chips {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
  }
  .cal-chip {
    text-align: left;
    font-size: 0.72rem;
    padding: 0.2rem 0.35rem;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
    cursor: pointer;
    display: flex;
    flex-direction: column;
  }
  .chip-selected {
    border-color: var(--accent);
    background: var(--accent);
    color: var(--accent-ink);
  }
  .chip-canceled {
    text-decoration: line-through;
    opacity: 0.65;
  }
  .chip-completed {
    border-color: var(--accent);
  }
  .session-canceled {
    opacity: 0.75;
  }
  .section-kicker {
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
  }
  .prior-details summary {
    cursor: pointer;
    font-size: 0.82rem;
    color: var(--accent);
  }
  .history-list {
    margin: 0.4rem 0 0;
    padding-left: 1.2rem;
    font-size: 0.84rem;
  }
  .in-person-runner {
    border: 2px solid var(--accent);
  }
  .pill-inperson {
    background: var(--accent);
    color: var(--accent-ink);
    border-color: var(--accent);
  }
  .runner-touch-btn {
    min-height: 44px;
  }
  .runner-input {
    min-height: 44px;
  }
  .skipped-row {
    border-color: var(--danger);
    opacity: 0.88;
  }
  .skip-reason-text {
    margin: 0;
    font-size: 0.86rem;
    color: var(--danger);
  }
  @media (max-width: 720px) {
    .cal-cell {
      min-height: 68px;
    }
  }
</style>
