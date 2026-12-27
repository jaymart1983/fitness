import { apiFetch, type MeResponse, type SessionUser, type SSOApp } from '$lib/mwap/api.js';
import type { RtcCall } from '$lib/mwap/components/VideoCallOverlay.svelte';

export interface LoginHistoryEntry {
  id: string;
  user_id: string;
  provider: string;
  ip_address?: string;
  user_agent?: string;
  location?: string;
  logged_in_at: string;
}

export type FitnessRole = 'admin' | 'trainer' | 'client' | 'support';

export interface GymMediaItem {
  id: string;
  asset_id: string;
  kind: 'image' | 'video';
  caption?: string;
  created_at: string;
}

export interface AssignedTrainerSummary {
  user_id: string;
  display_name: string;
  email?: string;
  avatar_asset_id?: string;
  status_badge?: string;
}

export interface OnboardingStatus {
  completed_count: number;
  total_count: number;
  profile_complete: boolean;
  goals_complete: boolean;
  health_complete: boolean;
  gym_complete: boolean;
  completed_at?: string;
  health_disclaimer_text: string;
}

export interface FitnessProfile {
  user_id: string;
  email: string;
  display_name: string;
  role: FitnessRole;
  address?: string;
  phone_number: string;
  avatar_asset_id?: string;
  preferred_gym_name?: string;
  preferred_gym_address?: string;
  preferred_gym_lat?: number | null;
  preferred_gym_lng?: number | null;
  gym_type?: '' | 'commercial' | 'home';
  gym_notes?: string;
  gym_media?: GymMediaItem[];
  opt_out_email: boolean;
  opt_out_sms: boolean;
  opt_out_chat: boolean;
  chat_mirror_email: boolean;
  chat_mirror_sms: boolean;
  unlinked: boolean;
  trainer_id?: string;
  shared_with_trainer_ids?: string[];
  status_badge: string;
  status_note?: string;
  available_for_calls: boolean;
  ai_auto_reply: boolean;
  goals?: string;
  health_concerns?: string;
  health_disclaimer_accepted_at?: string;
  onboarding_completed_at?: string;
  login_history?: LoginHistoryEntry[];
}

export interface ClientRosterEntry {
  user_id: string;
  display_name: string;
  email?: string;
  phone_number?: string;
  avatar_asset_id?: string;
  preferred_gym_name?: string;
  preferred_gym_address?: string;
  gym_type?: '' | 'commercial' | 'home';
  gym_notes?: string;
  gym_media?: GymMediaItem[];
  opt_out_email?: boolean;
  opt_out_sms?: boolean;
  opt_out_chat?: boolean;
  chat_mirror_email?: boolean;
  chat_mirror_sms?: boolean;
  unlinked?: boolean;
  trainer_id: string;
  trainer_name: string;
  shared_with_trainer_ids?: string[];
  status_badge: string;
  status_note: string;
  goals?: string;
  health_concerns?: string;
  health_disclaimer_accepted_at?: string;
  onboarding_completed_at?: string;
  ai_auto_reply: boolean;
  can_access: boolean;
  is_owner: boolean;
  room_id?: string;
  equipment_count: number;
  pending_checks: number;
  upcoming_sessions: number;
}

export interface ClientGroup {
  id: string;
  trainer_id: string;
  name: string;
  description?: string;
  kind: 'manual' | 'gym';
  gym_name?: string;
  client_ids: string[];
}

export interface TrainerNotification {
  id: string;
  kind: 'message' | 'form_check' | 'unlinked_client' | 'goal_updated' | 'session_canceled' | 'equipment_intake';
  client_id: string;
  client_name: string;
  room_id?: string;
  title: string;
  snippet: string;
  channel?: string;
  priority?: string;
  link_url: string;
  created_at: string;
}

export interface ActiveScope {
  kind: 'all' | 'client' | 'group';
  id: string;
  label: string;
}

class FitnessScopeStore {
  loaded = $state(false);
  authenticated = $state(false);
  me = $state<FitnessProfile | null>(null);
  assignedTrainer = $state<AssignedTrainerSummary | null>(null);
  onboarding = $state<OnboardingStatus | null>(null);
  authUser = $state<SessionUser | null>(null);
  meResponse = $state<MeResponse | null>(null);
  capabilities = $state<string[]>([]);
  canPreviewRoles = $state(false);
  ssoEnabled = $state(false);
  ssoApps = $state<SSOApp[]>([]);
  myClients = $state<ClientRosterEntry[]>([]);
  unlinkedClients = $state<ClientRosterEntry[]>([]);
  otherClients = $state<ClientRosterEntry[]>([]);
  trainers = $state<FitnessProfile[]>([]);
  manualGroups = $state<ClientGroup[]>([]);
  autoGymGroups = $state<ClientGroup[]>([]);
  notifications = $state<TrainerNotification[]>([]);
  unreadNotificationsCount = $state(0);
  scope = $state<ActiveScope>({ kind: 'all', id: '', label: 'All Clients' });
  activeCall = $state<RtcCall | null>(null);
  callError = $state('');

  get role(): FitnessRole {
    return this.me?.role ?? 'client';
  }

  hasCapability(cap: string): boolean {
    if (this.capabilities.length > 0) {
      return this.capabilities.includes(cap);
    }
    const r = this.role;
    if (r === 'admin') return true;
    if (r === 'trainer') return cap !== 'admin.panel';
    if (r === 'support') return cap === 'library.workouts' || cap === 'library.equipment';
    return cap === 'client.data';
  }

  get isAdmin(): boolean {
    return this.hasCapability('admin.panel');
  }

  /** True for both Trainer and Admin (Admin inherits all Trainer capabilities). */
  get isTrainer(): boolean {
    return this.hasCapability('trainer.tools');
  }

  get isSupport(): boolean {
    return this.role === 'support';
  }

  /** True when the signed-in user is a client who has not yet been matched with a trainer. */
  get isUnlinkedClient(): boolean {
    if (!this.me || this.role !== 'client') return false;
    return Boolean(this.me.unlinked) || !this.me.trainer_id;
  }

  get selectedClientId(): string | null {
    return this.scope.kind === 'client' && this.scope.id ? this.scope.id : null;
  }

  get selectedClient(): ClientRosterEntry | null {
    if (this.scope.kind !== 'client' || !this.scope.id) return null;
    return this.myClients.find((c) => c.user_id === this.scope.id) ?? null;
  }

  get selectedGroup(): ClientGroup | null {
    if (this.scope.kind !== 'group' || !this.scope.id) return null;
    return (
      this.manualGroups.find((g) => g.id === this.scope.id) ??
      this.autoGymGroups.find((g) => g.id === this.scope.id) ??
      null
    );
  }

  /** Effective client_id query param for single-client API calls. */
  get effectiveClientId(): string {
    if (!this.me) return '';
    if (this.me.role === 'client') return this.me.user_id;
    return this.scope.kind === 'client' ? this.scope.id : '';
  }

  /** Query string suffix (?client_id=... or ?group_id=...) for scoped Wave 2 API calls. */
  get scopeQueryString(): string {
    if (!this.me) return '';
    if (this.me.role === 'client') {
      return `client_id=${encodeURIComponent(this.me.user_id)}`;
    }
    if (this.scope.kind === 'client' && this.scope.id) {
      return `client_id=${encodeURIComponent(this.scope.id)}`;
    }
    if (this.scope.kind === 'group' && this.scope.id) {
      return `group_id=${encodeURIComponent(this.scope.id)}`;
    }
    return '';
  }

  updateAuthUser(u: SessionUser) {
    this.authUser = u;
    if (this.meResponse) {
      this.meResponse = { ...this.meResponse, user: u };
    }
    if (this.me && u.display_name) {
      this.me = { ...this.me, display_name: u.display_name };
    }
  }

  async refresh() {
    try {
      const [sum, authMe] = await Promise.all([
        apiFetch<{
          profile: FitnessProfile;
          assigned_trainer?: AssignedTrainerSummary | null;
          onboarding?: OnboardingStatus | null;
          capabilities?: string[];
          can_preview_roles?: boolean;
          sso_enabled?: boolean;
          sso_apps?: SSOApp[];
        }>('/api/fitness/summary'),
        apiFetch<MeResponse>('/api/me').catch(() => null)
      ]);
      this.me = sum.profile;
      this.assignedTrainer = sum.assigned_trainer ?? null;
      this.onboarding = sum.onboarding ?? null;
      this.meResponse = authMe;
      this.authUser = authMe?.user ?? {
        id: sum.profile.user_id,
        email: sum.profile.email,
        display_name: sum.profile.display_name,
        avatar_url: sum.profile.avatar_asset_id
          ? `/api/media/${encodeURIComponent(sum.profile.avatar_asset_id)}`
          : '',
        role: sum.profile.role === 'admin' ? 'admin' : 'member'
      };
      this.capabilities = sum.capabilities ?? [];
      this.canPreviewRoles = Boolean(sum.can_preview_roles);
      const allowSwitcher = Boolean(sum.sso_enabled) && this.isAdmin;
      this.ssoEnabled = allowSwitcher;
      this.ssoApps = allowSwitcher ? (sum.sso_apps ?? []) : [];
      this.authenticated = true;

      if (this.isTrainer) {
        const [roster, notif] = await Promise.all([
          apiFetch<{
            my_clients: ClientRosterEntry[];
            unlinked_clients: ClientRosterEntry[];
            other_clients: ClientRosterEntry[];
            trainers: FitnessProfile[];
            manual_groups: ClientGroup[];
            auto_gym_groups: ClientGroup[];
          }>('/api/fitness/clients'),
          apiFetch<{ notifications: TrainerNotification[]; unread_count: number }>('/api/fitness/notifications')
        ]);
        this.myClients = roster.my_clients ?? [];
        this.unlinkedClients = roster.unlinked_clients ?? [];
        this.otherClients = roster.other_clients ?? [];
        this.trainers = roster.trainers ?? [];
        this.manualGroups = roster.manual_groups ?? [];
        this.autoGymGroups = roster.auto_gym_groups ?? [];
        this.notifications = notif.notifications ?? [];
        this.unreadNotificationsCount = notif.unread_count ?? this.notifications.length;

        // Validate current scope still exists.
        if (this.scope.kind === 'client' && !this.myClients.some((c) => c.user_id === this.scope.id)) {
          this.selectAll();
        } else if (
          this.scope.kind === 'group' &&
          !this.manualGroups.some((g) => g.id === this.scope.id) &&
          !this.autoGymGroups.some((g) => g.id === this.scope.id)
        ) {
          this.selectAll();
        } else if (this.scope.kind === 'all') {
          this.scope = { kind: 'all', id: '', label: `${sum.profile.display_name} (All)` };
        }
      } else {
        const notif = await apiFetch<{ notifications: TrainerNotification[]; unread_count: number }>(
          '/api/fitness/notifications'
        ).catch(() => ({ notifications: [], unread_count: 0 }));
        this.myClients = [];
        this.unlinkedClients = [];
        this.otherClients = [];
        this.manualGroups = [];
        this.autoGymGroups = [];
        this.notifications = notif.notifications ?? [];
        this.unreadNotificationsCount = notif.unread_count ?? this.notifications.length;
        this.scope = { kind: 'client', id: sum.profile.user_id, label: sum.profile.display_name };
      }
    } catch {
      this.authenticated = false;
      this.me = null;
    } finally {
      this.loaded = true;
    }
  }

  selectAll() {
    const label = this.me ? `${this.me.display_name} (All)` : 'All Clients';
    this.scope = { kind: 'all', id: '', label };
  }

  selectClient(clientId: string | null) {
    if (!clientId) {
      this.selectAll();
      return;
    }
    const cli = this.myClients.find((c) => c.user_id === clientId);
    this.scope = {
      kind: 'client',
      id: clientId,
      label: cli ? cli.display_name : 'Client'
    };
  }

  selectGroup(group: ClientGroup) {
    this.scope = {
      kind: 'group',
      id: group.id,
      label: group.kind === 'gym' ? `Gym: ${group.name}` : `Group: ${group.name}`
    };
  }

  async claimClient(clientId: string) {
    await apiFetch(`/api/fitness/clients/${encodeURIComponent(clientId)}/claim`, {
      method: 'POST'
    });
    await this.refresh();
    this.selectClient(clientId);
  }

  async createGroup(name: string, description: string, clientIds: string[]) {
    const created = await apiFetch<ClientGroup>('/api/fitness/groups', {
      method: 'POST',
      body: JSON.stringify({ name, description, client_ids: clientIds })
    });
    await this.refresh();
    this.selectGroup(created);
    return created;
  }

  async deleteGroup(groupId: string) {
    await apiFetch(`/api/fitness/groups/${encodeURIComponent(groupId)}`, {
      method: 'DELETE'
    });
    if (this.scope.kind === 'group' && this.scope.id === groupId) {
      this.selectAll();
    }
    await this.refresh();
  }

  async switchRole() {
    if (!this.me || !this.canPreviewRoles) return;
    const nextRole: FitnessRole = this.isTrainer ? 'client' : 'admin';
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(this.me.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ role: nextRole })
    });
    this.selectAll();
    await this.refresh();
  }

  async startCall(calleeId: string, calleeName: string, context: string) {
    this.callError = '';
    try {
      this.activeCall = await apiFetch<RtcCall>('/api/rtc/calls', {
        method: 'POST',
        body: JSON.stringify({ callee_id: calleeId, callee_name: calleeName, context })
      });
    } catch (err) {
      this.callError = err instanceof Error ? err.message : 'Unable to start video call';
    }
  }
}

export const scopeStore = new FitnessScopeStore();
