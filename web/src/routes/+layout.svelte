<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import { apiFetch } from '$lib/mwap/api.js';
  import VideoCallOverlay, { type RtcCall } from '$lib/mwap/components/VideoCallOverlay.svelte';

  let { children }: { children: Snippet } = $props();

  interface UserSummary {
    profile: {
      user_id: string;
      display_name: string;
      email: string;
      role: 'trainer' | 'client';
      trainer_id?: string;
      available_for_calls: boolean;
      ai_auto_reply: boolean;
    };
  }

  let userId = $state('');
  let userName = $state('');
  let userRole = $state<'trainer' | 'client'>('client');
  let trainerId = $state('trainer-default');
  let activeCall = $state<RtcCall | null>(null);
  let callError = $state('');

  async function loadUser() {
    try {
      const res = await apiFetch<UserSummary>('/api/fitness/summary');
      userId = res.profile.user_id;
      userName = res.profile.display_name || res.profile.email;
      userRole = res.profile.role;
      trainerId = res.profile.trainer_id || 'trainer-default';
    } catch {
      // Unauthenticated: user can sign in from the home page.
    }
  }

  async function startQuickVideoCall() {
    if (!userId) return;
    callError = '';
    try {
      activeCall = await apiFetch<RtcCall>('/api/rtc/calls', {
        method: 'POST',
        body: JSON.stringify({
          callee_id: trainerId,
          callee_name: 'Trainer',
          context: 'Live Workout Form / Equipment Check'
        })
      });
    } catch (err) {
      callError = err instanceof Error ? err.message : 'Unable to start call';
    }
  }

  $effect(() => {
    void loadUser();
  });
</script>

<div class="shell">
  <header class="topbar mwap-card">
    <div class="brand-row">
      <a href="/" class="brand">Fitness</a>
      {#if userName}
        <span class="pill">{userRole === 'trainer' ? 'Trainer' : 'Client'}</span>
      {/if}
    </div>
    <nav class="nav-links" aria-label="Main navigation">
      <a href="/">Dashboard</a>
      <a href="/workouts">Workouts</a>
      <a href="/programs">Programs</a>
      <a href="/equipment">Equipment</a>
      <a href="/chat">Chat &amp; Form</a>
      <a href="/reminders">Reminders</a>
      <a href="/settings">Settings</a>
    </nav>
    {#if userId}
      <button type="button" class="mwap-btn mwap-btn-primary" onclick={startQuickVideoCall}>
        Live Video Call
      </button>
    {/if}
  </header>

  {#if callError}
    <p class="muted" role="alert">{callError}</p>
  {/if}

  <main>
    {@render children()}
  </main>
</div>

{#if userId}
  <VideoCallOverlay currentUserId={userId} bind:activeCall />
{/if}

<style>
  .shell {
    max-width: 1180px;
    margin: 0 auto;
    padding: 1rem;
    display: flex;
    flex-direction: column;
    gap: 1.1rem;
  }
  .topbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .brand-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }
  .brand {
    font-size: 1.15rem;
    font-weight: 700;
    color: var(--text);
  }
  .nav-links {
    display: flex;
    flex-wrap: wrap;
    gap: 0.9rem;
    font-weight: 500;
  }
</style>
