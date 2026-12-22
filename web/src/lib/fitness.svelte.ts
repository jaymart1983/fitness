import { apiFetch } from '$lib/mwap/api.js';
import type { RtcCall } from '$lib/mwap/components/VideoCallOverlay.svelte';

export interface FitnessProfile {
  user_id: string;
  email: string;
  display_name: string;
  role: 'trainer' | 'client';
  phone_number: string;
  trainer_id?: string;
  shared_with_trainer_ids?: string[];
  status_badge: string;
  status_note?: string;
  available_for_calls: boolean;
  ai_auto_reply: boolean;
  goals?: string;
}

export interface ClientRosterEntry {
  user_id: string;
  display_name: string;
  email?: string;
  phone_number?: string;
  trainer_id: string;
  trainer_name: string;
  shared_with_trainer_ids?: string[];
  status_badge: string;
  status_note: string;
  goals?: string;
  ai_auto_reply: boolean;
  can_access: boolean;
  is_owner: boolean;
  room_id?: string;
  equipment_count: number;
  pending_checks: number;
  upcoming_sessions: number;
}

export interface TrainerNotification {
  id: string;
  kind: 'message' | 'form_check';
  client_id: string;
  client_name: string;
  room_id?: string;
  title: string;
  snippet: string;
  channel?: string;
  link_url: string;
  created_at: string;
}

class FitnessWorkspace {
  loaded = $state(false);
  authenticated = $state(false);
  me = $state<FitnessProfile | null>(null);
  myClients = $state<ClientRosterEntry[]>([]);
  otherClients = $state<ClientRosterEntry[]>([]);
  trainers = $state<FitnessProfile[]>([]);
  notifications = $state<TrainerNotification[]>([]);
  selectedClientId = $state<string | null>(null);
  activeCall = $state<RtcCall | null>(null);
  callError = $state('');

  get isTrainer(): boolean {
    return this.me?.role === 'trainer';
  }

  get selectedClient(): ClientRosterEntry | null {
    if (!this.selectedClientId) return null;
    return this.myClients.find((c) => c.user_id === this.selectedClientId) ?? null;
  }

  /** Effective client_id query param for API calls:
   *  - Client role: always own user_id
   *  - Trainer role with a client selected: selectedClientId
   *  - Trainer (Me) scope: empty string (all accessible clients)
   */
  get effectiveClientId(): string {
    if (!this.me) return '';
    if (this.me.role === 'client') return this.me.user_id;
    return this.selectedClientId ?? '';
  }

  async refresh() {
    try {
      const sum = await apiFetch<{ profile: FitnessProfile }>('/api/fitness/summary');
      this.me = sum.profile;
      this.authenticated = true;

      if (sum.profile.role === 'trainer') {
        const [roster, notif] = await Promise.all([
          apiFetch<{
            my_clients: ClientRosterEntry[];
            other_clients: ClientRosterEntry[];
            trainers: FitnessProfile[];
          }>('/api/fitness/clients'),
          apiFetch<{ notifications: TrainerNotification[] }>('/api/fitness/notifications')
        ]);
        this.myClients = roster.my_clients ?? [];
        this.otherClients = roster.other_clients ?? [];
        this.trainers = roster.trainers ?? [];
        this.notifications = notif.notifications ?? [];
        if (this.selectedClientId && !this.myClients.some((c) => c.user_id === this.selectedClientId)) {
          this.selectedClientId = null;
        }
      } else {
        this.myClients = [];
        this.otherClients = [];
        this.notifications = [];
        this.selectedClientId = null;
      }
    } catch {
      this.authenticated = false;
      this.me = null;
    } finally {
      this.loaded = true;
    }
  }

  selectClient(clientId: string | null) {
    this.selectedClientId = clientId;
  }

  async switchRole() {
    if (!this.me) return;
    const nextRole = this.me.role === 'trainer' ? 'client' : 'trainer';
    await apiFetch(`/api/fitness/profiles/${encodeURIComponent(this.me.user_id)}`, {
      method: 'PUT',
      body: JSON.stringify({ role: nextRole })
    });
    this.selectedClientId = null;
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

export const workspace = new FitnessWorkspace();
