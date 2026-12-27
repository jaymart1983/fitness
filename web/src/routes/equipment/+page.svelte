<script lang="ts">
  import { apiFetch } from '$lib/mwap/api.js';
  import { scopeStore, type GymMediaItem } from '$lib/fitness/scope.svelte.js';
  import MediaAttachmentInput from '$lib/components/MediaAttachmentInput.svelte';

  interface EquipmentBrandPhoto {
    asset_id: string;
    brand: string;
    caption?: string;
    added_by?: string;
  }

  interface EquipmentCommentView {
    id: string;
    trainer_id: string;
    trainer_name: string;
    text: string;
    created_at: string;
  }

  interface EquipmentCatalogItem {
    id: string;
    scope: 'global' | 'private' | 'override';
    parent_global_id?: string;
    overrides_global_id?: string;
    trainer_id?: string;
    name: string;
    category: string;
    description?: string;
    brand_photos: EquipmentBrandPhoto[];
    comments: EquipmentCommentView[];
    photo_asset_ids?: string[];
  }

  interface ClientEquipmentItem {
    id: string;
    client_id: string;
    catalog_id?: string;
    name: string;
    category: string;
    details: string;
    photo_asset_id?: string;
    detected_by_ai: boolean;
    confirmed: boolean;
  }

  interface EquipmentSubmission {
    id: string;
    client_id: string;
    client_name?: string;
    trainer_id: string;
    media_asset_ids: string[];
    client_notes?: string;
    ai_suggested_name: string;
    ai_suggested_category: string;
    ai_suggested_details: string;
    matched_equipment_id?: string;
    matched_equipment_name?: string;
    matched_scope?: string;
    confidence: number;
    status: 'pending' | 'approved' | 'merged' | 'rejected';
    reviewer_notes?: string;
    created_at: string;
  }

  interface GymSearchResult {
    name: string;
    address: string;
    lat: number;
    lng: number;
  }

  interface ReviewDraft {
    name: string;
    category: string;
    details: string;
    scope: 'global' | 'private';
    targetEquipmentId: string;
    brand: string;
    caption: string;
    reviewerNotes: string;
  }

  const CATEGORIES = [
    'Free Weights',
    'Benches & Racks',
    'Machines',
    'Cardio',
    'Accessories',
    'Mobility',
    'Conditioning',
    'General'
  ];

  let clientItems = $state<ClientEquipmentItem[]>([]);
  let catalog = $state<EquipmentCatalogItem[]>([]);
  let submissions = $state<EquipmentSubmission[]>([]);
  let pendingCount = $state(0);

  let loading = $state(false);
  let statusMsg = $state('');
  let errorMsg = $state('');

  // Client My Gym state (Commercial vs Home, Address, GPS, Notes, Equipment picker, Photos & Videos)
  let gymType = $state<'' | 'commercial' | 'home'>('');
  let gymName = $state('');
  let gymAddress = $state('');
  let gymLat = $state<number | null>(null);
  let gymLng = $state<number | null>(null);
  let gymNotes = $state('');
  let gymMedia = $state<GymMediaItem[]>([]);
  let savingGym = $state(false);
  let locatingGym = $state(false);

  // Local Gym Search Autocomplete (OpenStreetMap Nominatim via /api/fitness/gyms/search)
  let gymSearchQuery = $state('');
  let gymSearchResults = $state<GymSearchResult[]>([]);
  let gymSearchLoading = $state(false);
  let gymSearchOpen = $state(false);
  let gymSearchHint = $state('');
  let gymSearchTimer: ReturnType<typeof setTimeout> | null = null;

  // Client My Gym media uploader (uses reusable MediaAttachmentInput — zero raw asset IDs)
  let newGymPhotoAssetId = $state('');
  let newGymPhotoCaption = $state('');
  let newGymVideoAssetId = $state('');
  let newGymVideoCaption = $state('');

  // Client My Gym custom equipment + catalog search
  let myGymCatalogSearch = $state('');
  let customEquipName = $state('');
  let customEquipCategory = $state('Free Weights');
  let customEquipDetails = $state('');
  let addingMyEquip = $state(false);

  // Client scan state
  let scanning = $state(false);
  let scanNotes = $state('');

  // Catalog filter state
  let scopeFilter = $state<'all' | 'global' | 'private'>('all');
  let searchQuery = $state('');

  // Trainer: Add new equipment form state
  let showAddForm = $state(false);
  let newName = $state('');
  let newCategory = $state('Free Weights');
  let newDescription = $state('');
  let newScope = $state<'global' | 'private'>('global');
  let newBrand = $state('');
  let newBrandCaption = $state('');
  let newBrandAssetId = $state('');
  let newComment = $state('');
  let uploadingNewPhoto = $state(false);

  // Trainer: Inline Override state
  let overridingId = $state<string | null>(null);
  let overrideName = $state('');
  let overrideCategory = $state('Free Weights');
  let overrideDescription = $state('');

  // Trainer: Inline Additive Contribution (brand photo / comment) state
  let contributingId = $state<string | null>(null);
  let contribBrand = $state('');
  let contribCaption = $state('');
  let contribAssetId = $state('');
  let contribComment = $state('');
  let uploadingContribPhoto = $state(false);

  // Trainer: Review Queue per-submission editable drafts
  let reviewDrafts = $state<Record<string, ReviewDraft>>({});
  let decidingId = $state<string | null>(null);

  const filteredCatalog = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    return catalog.filter((item) => {
      if (scopeFilter === 'global' && item.scope !== 'global') return false;
      if (scopeFilter === 'private' && item.scope === 'global') return false;
      if (!q) return true;
      return (
        item.name.toLowerCase().includes(q) ||
        item.category.toLowerCase().includes(q) ||
        (item.description ?? '').toLowerCase().includes(q) ||
        (item.brand_photos ?? []).some(
          (bp) =>
            bp.brand.toLowerCase().includes(q) ||
            (bp.caption ?? '').toLowerCase().includes(q)
        )
      );
    });
  });

  const clientCatalogMatches = $derived.by(() => {
    const q = myGymCatalogSearch.trim().toLowerCase();
    return catalog.filter((item) => {
      if (!q) return true;
      return item.name.toLowerCase().includes(q) || item.category.toLowerCase().includes(q);
    });
  });

  function hasCatalogItemInMyGym(catId: string): boolean {
    return clientItems.some((ci) => ci.catalog_id === catId);
  }

  function syncMyGymFromProfile() {
    const me = scopeStore.me;
    if (!me) return;
    gymType = me.gym_type || '';
    gymName = me.preferred_gym_name || '';
    gymAddress = me.preferred_gym_address || '';
    gymLat = me.preferred_gym_lat ?? null;
    gymLng = me.preferred_gym_lng ?? null;
    gymNotes = me.gym_notes || '';
    gymMedia = [...(me.gym_media ?? [])];
  }

  async function saveMyGymDetails(e?: SubmitEvent) {
    e?.preventDefault();
    savingGym = true;
    errorMsg = '';
    statusMsg = '';
    try {
      const payload: Record<string, unknown> = {
        gym_type: gymType,
        preferred_gym_name: gymName.trim(),
        preferred_gym_address: gymAddress.trim(),
        gym_notes: gymNotes.trim(),
        gym_media: gymMedia
      };
      if (typeof gymLat === 'number' && typeof gymLng === 'number') {
        payload.preferred_gym_lat = gymLat;
        payload.preferred_gym_lng = gymLng;
      }
      await apiFetch('/api/fitness/onboarding', {
        method: 'PUT',
        body: JSON.stringify(payload)
      });
      statusMsg = 'My Gym details saved.';
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save My Gym details.';
    } finally {
      savingGym = false;
    }
  }

  function handleGymSearchInput() {
    if (gymSearchTimer) {
      clearTimeout(gymSearchTimer);
      gymSearchTimer = null;
    }
    const q = gymSearchQuery.trim();
    if (q.length < 2) {
      gymSearchResults = [];
      gymSearchOpen = false;
      gymSearchLoading = false;
      gymSearchHint = '';
      return;
    }
    gymSearchLoading = true;
    gymSearchHint = '';
    gymSearchTimer = setTimeout(() => {
      void runLocalGymSearch(q);
    }, 350);
  }

  async function runLocalGymSearch(q: string) {
    gymSearchLoading = true;
    gymSearchHint = '';
    try {
      const params = new URLSearchParams({ q });
      const nearAddr = (scopeStore.me?.address || scopeStore.authUser?.profile?.address || '').trim();
      if (nearAddr) {
        params.set('near', nearAddr);
      }
      if (typeof gymLat === 'number' && typeof gymLng === 'number') {
        params.set('lat', String(gymLat));
        params.set('lng', String(gymLng));
      }
      const res = await apiFetch<{
        results: GymSearchResult[];
        degraded?: boolean;
        message?: string;
      }>(`/api/fitness/gyms/search?${params.toString()}`);
      gymSearchResults = res.results ?? [];
      gymSearchOpen = true;
      if (res.degraded && res.message) {
        gymSearchHint = res.message;
      } else if (gymSearchResults.length === 0) {
        gymSearchHint = 'No matching gyms found — enter your gym name and address below.';
      }
    } catch {
      gymSearchResults = [];
      gymSearchOpen = true;
      gymSearchHint = 'Gym search is temporarily unavailable; enter your gym details manually below.';
    } finally {
      gymSearchLoading = false;
    }
  }

  function selectGymSearchResult(item: GymSearchResult) {
    if (!gymType) {
      gymType = 'commercial';
    }
    gymName = item.name;
    gymAddress = item.address;
    gymLat = item.lat;
    gymLng = item.lng;
    gymSearchQuery = item.name;
    gymSearchResults = [];
    gymSearchOpen = false;
    gymSearchHint = '';
    statusMsg = `Selected ${item.name} — review or edit below, then click Save My Gym Details.`;
  }

  function captureGymGPS() {
    if (typeof navigator === 'undefined' || !('geolocation' in navigator)) {
      errorMsg = 'GPS location is unavailable in this browser.';
      return;
    }
    locatingGym = true;
    errorMsg = '';
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        gymLat = Number(pos.coords.latitude.toFixed(6));
        gymLng = Number(pos.coords.longitude.toFixed(6));
        locatingGym = false;
        statusMsg = 'GPS pin captured — click Save My Gym Details to persist.';
      },
      () => {
        locatingGym = false;
        errorMsg = 'Unable to get GPS pin. Check location permission or enter your gym address above.';
      },
      { enableHighAccuracy: true, timeout: 8000 }
    );
  }

  async function appendMyGymMedia(kind: 'image' | 'video') {
    const assetId = kind === 'image' ? newGymPhotoAssetId : newGymVideoAssetId;
    const caption = (kind === 'image' ? newGymPhotoCaption : newGymVideoCaption).trim();
    if (!assetId) return;
    const nextItem: GymMediaItem = {
      id: `gmed-${Date.now()}`,
      asset_id: assetId,
      kind,
      caption,
      created_at: new Date().toISOString()
    };
    gymMedia = [...gymMedia, nextItem];
    if (kind === 'image') {
      newGymPhotoAssetId = '';
      newGymPhotoCaption = '';
    } else {
      newGymVideoAssetId = '';
      newGymVideoCaption = '';
    }
    await saveMyGymDetails();
  }

  async function removeMyGymMedia(id: string) {
    gymMedia = gymMedia.filter((m) => m.id !== id);
    await saveMyGymDetails();
  }

  async function addCatalogItemToMyGym(cat: EquipmentCatalogItem) {
    addingMyEquip = true;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch('/api/fitness/my-gym/equipment', {
        method: 'POST',
        body: JSON.stringify({ catalog_id: cat.id })
      });
      statusMsg = `Added ${cat.name} to My Gym.`;
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to add equipment.';
    } finally {
      addingMyEquip = false;
    }
  }

  async function addCustomItemToMyGym(e: SubmitEvent) {
    e.preventDefault();
    if (!customEquipName.trim() || addingMyEquip) return;
    addingMyEquip = true;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch('/api/fitness/my-gym/equipment', {
        method: 'POST',
        body: JSON.stringify({
          name: customEquipName.trim(),
          category: customEquipCategory,
          details: customEquipDetails.trim()
        })
      });
      customEquipName = '';
      customEquipDetails = '';
      statusMsg = 'Custom equipment added to My Gym.';
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to add custom equipment.';
    } finally {
      addingMyEquip = false;
    }
  }

  async function removeMyGymEquipment(id: string) {
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/my-gym/equipment/${encodeURIComponent(id)}`, {
        method: 'DELETE'
      });
      statusMsg = 'Removed equipment item from My Gym.';
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to remove equipment.';
    }
  }

  const pendingSubmissions = $derived(
    submissions.filter((sub) => sub.status === 'pending')
  );

  function clientNameFor(cid: string): string {
    return scopeStore.myClients.find((c) => c.user_id === cid)?.display_name ?? cid;
  }

  function submissionStatusLabel(status: EquipmentSubmission['status']): string {
    switch (status) {
      case 'pending':
        return 'Pending Review';
      case 'approved':
        return 'Approved';
      case 'merged':
        return 'Linked';
      case 'rejected':
        return 'Declined';
    }
  }

  function syncDrafts(list: EquipmentSubmission[]) {
    const next: Record<string, ReviewDraft> = { ...reviewDrafts };
    for (const sub of list) {
      if (!next[sub.id]) {
        next[sub.id] = {
          name: sub.ai_suggested_name,
          category: sub.ai_suggested_category || 'General',
          details: sub.ai_suggested_details || '',
          scope: 'private',
          targetEquipmentId: sub.matched_equipment_id || '',
          brand: '',
          caption: sub.ai_suggested_details || '',
          reviewerNotes: ''
        };
      }
    }
    reviewDrafts = next;
  }

  async function loadAll() {
    loading = true;
    errorMsg = '';
    try {
      const qs = scopeStore.scopeQueryString ? `?${scopeStore.scopeQueryString}` : '';
      const res = await apiFetch<{
        equipment: ClientEquipmentItem[];
        catalog: EquipmentCatalogItem[];
        submissions: EquipmentSubmission[];
        pending_count: number;
      }>(`/api/fitness/equipment${qs}`);
      clientItems = res.equipment ?? [];
      catalog = res.catalog ?? [];
      submissions = res.submissions ?? [];
      pendingCount = res.pending_count ?? 0;
      syncDrafts(submissions);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to load equipment';
    } finally {
      loading = false;
    }
  }

  async function uploadSingleMedia(file: File): Promise<string> {
    const resp = await fetch('/api/media/upload', {
      method: 'POST',
      credentials: 'include',
      body: file
    });
    if (!resp.ok) {
      throw new Error(`Upload failed (${resp.status})`);
    }
    const data = (await resp.json()) as { id: string };
    return data.id;
  }

  async function handleNewBrandPhotoUpload(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploadingNewPhoto = true;
    errorMsg = '';
    try {
      newBrandAssetId = await uploadSingleMedia(file);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Photo upload failed';
    } finally {
      uploadingNewPhoto = false;
      input.value = '';
    }
  }

  async function handleContribPhotoUpload(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    uploadingContribPhoto = true;
    errorMsg = '';
    try {
      contribAssetId = await uploadSingleMedia(file);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Photo upload failed';
    } finally {
      uploadingContribPhoto = false;
      input.value = '';
    }
  }

  async function createCatalogEquipment(e: SubmitEvent) {
    e.preventDefault();
    if (!newName.trim()) return;
    errorMsg = '';
    statusMsg = '';
    try {
      const brandPhotos: EquipmentBrandPhoto[] = [];
      if (newBrand.trim() || newBrandAssetId) {
        brandPhotos.push({
          asset_id: newBrandAssetId,
          brand: newBrand.trim() || 'Variation',
          caption: newBrandCaption.trim()
        });
      }
      await apiFetch('/api/fitness/equipment', {
        method: 'POST',
        body: JSON.stringify({
          name: newName.trim(),
          category: newCategory,
          description: newDescription.trim(),
          scope: newScope,
          brand_photos: brandPhotos,
          comment: newComment.trim(),
          client_id: scopeStore.selectedClientId ?? ''
        })
      });
      newName = '';
      newDescription = '';
      newBrand = '';
      newBrandCaption = '';
      newBrandAssetId = '';
      newComment = '';
      showAddForm = false;
      statusMsg = `Added ${newScope === 'global' ? 'Global' : 'Private'} equipment item.`;
      await loadAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to create equipment';
    }
  }

  function startOverride(item: EquipmentCatalogItem) {
    contributingId = null;
    overridingId = item.id;
    overrideName = item.name;
    overrideCategory = item.category || 'Free Weights';
    overrideDescription = item.description ?? '';
  }

  async function submitOverride(e: SubmitEvent, item: EquipmentCatalogItem) {
    e.preventDefault();
    errorMsg = '';
    statusMsg = '';
    const targetGlobalId = item.overrides_global_id || item.id;
    try {
      await apiFetch(`/api/fitness/equipment/${encodeURIComponent(targetGlobalId)}/override`, {
        method: 'POST',
        body: JSON.stringify({
          name: overrideName.trim(),
          category: overrideCategory,
          description: overrideDescription.trim()
        })
      });
      overridingId = null;
      statusMsg = `Saved private override for ${overrideName.trim() || item.name}. Other trainers still see the original global item.`;
      await loadAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save private override';
    }
  }

  function startContribute(item: EquipmentCatalogItem) {
    overridingId = null;
    contributingId = item.id;
    contribBrand = '';
    contribCaption = '';
    contribAssetId = '';
    contribComment = '';
  }

  async function submitContribute(e: SubmitEvent, item: EquipmentCatalogItem) {
    e.preventDefault();
    if (!contribBrand.trim() && !contribAssetId && !contribComment.trim()) {
      errorMsg = 'Add a brand variation photo or a trainer comment.';
      return;
    }
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/equipment/${encodeURIComponent(item.id)}/contribute`, {
        method: 'POST',
        body: JSON.stringify({
          brand: contribBrand.trim(),
          caption: contribCaption.trim(),
          asset_id: contribAssetId,
          comment: contribComment.trim()
        })
      });
      contributingId = null;
      statusMsg = `Added contribution to ${item.name} without forking.`;
      await loadAll();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to add contribution';
    }
  }

  async function deleteCatalogOrClientItem(id: string, label: string) {
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/equipment/${encodeURIComponent(id)}`, {
        method: 'DELETE'
      });
      statusMsg = label;
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to remove equipment';
    }
  }

  async function linkCatalogToSelectedClient(item: EquipmentCatalogItem) {
    const cid = scopeStore.selectedClientId;
    if (!cid) return;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch('/api/fitness/equipment', {
        method: 'POST',
        body: JSON.stringify({
          client_id: cid,
          catalog_id: item.id,
          details: item.description ?? ''
        })
      });
      statusMsg = `Linked ${item.name} to ${scopeStore.selectedClient?.display_name ?? 'client'}.`;
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to link equipment';
    }
  }

  async function decideSubmission(
    sub: EquipmentSubmission,
    action: 'approve_new' | 'merge' | 'reject' | 'delete'
  ) {
    const draft = reviewDrafts[sub.id];
    if (!draft) return;
    if (action === 'merge' && !draft.targetEquipmentId) {
      errorMsg = 'Choose an existing catalog item to merge into.';
      return;
    }
    decidingId = sub.id;
    errorMsg = '';
    statusMsg = '';
    try {
      await apiFetch(`/api/fitness/equipment/submissions/${encodeURIComponent(sub.id)}/decide`, {
        method: 'POST',
        body: JSON.stringify({
          action,
          scope: draft.scope,
          target_equipment_id: draft.targetEquipmentId,
          name: draft.name.trim(),
          category: draft.category,
          details: draft.details.trim(),
          brand: draft.brand.trim(),
          caption: draft.caption.trim(),
          reviewer_notes: draft.reviewerNotes.trim()
        })
      });
      if (action === 'merge') {
        statusMsg = `Merged ${sub.ai_suggested_name} into existing catalog equipment and linked to ${sub.client_name ?? 'client'}.`;
      } else if (action === 'approve_new') {
        statusMsg = `Approved ${draft.name || sub.ai_suggested_name} as new ${draft.scope} equipment.`;
      } else if (action === 'reject') {
        statusMsg = `Marked submission for ${sub.ai_suggested_name} as declined.`;
      } else {
        statusMsg = `Deleted submission for ${sub.ai_suggested_name}.`;
      }
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Decision failed';
    } finally {
      decidingId = null;
    }
  }

  async function scanGymMedia(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const files = input.files;
    if (!files || files.length === 0) return;

    const cid = scopeStore.isTrainer
      ? scopeStore.selectedClientId || ''
      : scopeStore.me?.user_id || '';
    if (!cid) {
      errorMsg = 'Select a client in the left column before scanning media.';
      input.value = '';
      return;
    }

    scanning = true;
    errorMsg = '';
    statusMsg = `Uploading ${files.length} file(s) and running AI equipment parser…`;
    try {
      const assetIds: string[] = [];
      for (const file of Array.from(files)) {
        const id = await uploadSingleMedia(file);
        assetIds.push(id);
      }

      const scanRes = await apiFetch<{
        status: string;
        submissions: EquipmentSubmission[];
      }>('/api/fitness/equipment/scan', {
        method: 'POST',
        body: JSON.stringify({
          client_id: cid,
          media_asset_ids: assetIds,
          notes: scanNotes.trim()
        })
      });
      const count = scanRes.submissions?.length ?? 0;
      statusMsg = `AI parsed ${count} equipment item(s) and sent them to the Trainer Review Queue!`;
      scanNotes = '';
      await loadAll();
      await scopeStore.refresh();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Equipment scan failed';
    } finally {
      scanning = false;
      input.value = '';
    }
  }

  $effect(() => {
    // Re-run whenever auth or scope changes.
    void scopeStore.scopeQueryString;
    if (scopeStore.authenticated) {
      if (!scopeStore.isTrainer && !scopeStore.isSupport) {
        syncMyGymFromProfile();
      }
      void loadAll();
    }
  });
</script>

<div class="stack">
  {#if errorMsg}
    <div class="mwap-card alert-error" role="alert">{errorMsg}</div>
  {/if}
  {#if statusMsg}
    <div class="mwap-card alert-status" role="status" aria-live="polite">{statusMsg}</div>
  {/if}

  {#if scopeStore.isTrainer}
    <!-- TRAINER VIEW -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h1 style="margin:0;">Equipment</h1>
        <div class="row">
          {#if pendingCount > 0}
            <span class="pill pill-accent">{pendingCount} Pending Review</span>
          {/if}
          <button
            type="button"
            class="mwap-btn mwap-btn-primary"
            onclick={() => (showAddForm = !showAddForm)}
          >
            {showAddForm ? 'Close Form' : '+ Add Equipment'}
          </button>
        </div>
      </div>

      {#if showAddForm}
        <form class="sub-panel stack" onsubmit={createCatalogEquipment}>
          <h3 style="margin:0;">New Equipment Item</h3>
          <div class="grid-2">
            <label class="field">
              <span>Name</span>
              <input class="mwap-input" required placeholder="e.g. Trap Bar" bind:value={newName} />
            </label>
            <label class="field">
              <span>Category</span>
              <select class="mwap-input" bind:value={newCategory}>
                {#each CATEGORIES as cat (cat)}
                  <option value={cat}>{cat}</option>
                {/each}
              </select>
            </label>
            <label class="field">
              <span>Catalog Scope</span>
              <select class="mwap-input" bind:value={newScope}>
                <option value="global">Global (shared across all trainers)</option>
                <option value="private">Private (only visible to you &amp; your clients)</option>
              </select>
            </label>
            <label class="field">
              <span>Description</span>
              <input
                class="mwap-input"
                placeholder="Keep generic so multiple brands can link"
                bind:value={newDescription}
              />
            </label>
          </div>
          <div class="grid-3">
            <label class="field">
              <span>Brand Variation (optional)</span>
              <input class="mwap-input" placeholder="e.g. Rogue, Bowflex" bind:value={newBrand} />
            </label>
            <label class="field">
              <span>Variation Caption (optional)</span>
              <input class="mwap-input" placeholder="e.g. 5-50 lb hex set" bind:value={newBrandCaption} />
            </label>
            <div class="field">
              <span>Brand Photo (optional)</span>
              <label class="mwap-btn" style="cursor:pointer;">
                {uploadingNewPhoto ? 'Uploading…' : newBrandAssetId ? 'Photo Attached ✓' : 'Upload Photo'}
                <input type="file" accept="image/*" onchange={handleNewBrandPhotoUpload} hidden disabled={uploadingNewPhoto} />
              </label>
            </div>
          </div>
          <label class="field">
            <span>Initial Trainer Comment (optional)</span>
            <input class="mwap-input" placeholder="Setup or safety note for coaches" bind:value={newComment} />
          </label>
          <div class="row">
            <button type="submit" class="mwap-btn mwap-btn-primary">Save Equipment</button>
            <button type="button" class="mwap-btn" onclick={() => (showAddForm = false)}>Cancel</button>
          </div>
        </form>
      {/if}
    </section>

    <!-- Selected Client's My Gym Details & Photos/Videos (Trainer View) -->
    {#if scopeStore.selectedClient}
      <section class="mwap-card stack">
        <div class="row" style="justify-content:space-between;">
          <h2 style="margin:0;">{scopeStore.selectedClient.display_name} — My Gym</h2>
          <span class="pill">
            {scopeStore.selectedClient.gym_type === 'home'
              ? 'Home Gym'
              : scopeStore.selectedClient.gym_type === 'commercial'
                ? 'Commercial Gym'
                : 'Gym Profile'}
          </span>
        </div>
        <p class="muted" style="margin:0;">
          {scopeStore.selectedClient.preferred_gym_name || 'No gym name set'}
          {#if scopeStore.selectedClient.preferred_gym_address}
            · {scopeStore.selectedClient.preferred_gym_address}
          {/if}
        </p>
        {#if scopeStore.selectedClient.gym_notes}
          <p style="margin:0;white-space:pre-wrap;">{scopeStore.selectedClient.gym_notes}</p>
        {/if}
        {#if (scopeStore.selectedClient.gym_media?.length ?? 0) > 0}
          <div class="photo-strip">
            {#each scopeStore.selectedClient.gym_media ?? [] as gm (gm.id)}
              <figure class="photo-tile">
                {#if gm.kind === 'video'}
                  <video controls playsinline src="/api/media/{encodeURIComponent(gm.asset_id)}" class="gym-video-tile">
                    <track kind="captions" />
                  </video>
                {:else}
                  <img src="/api/media/{encodeURIComponent(gm.asset_id)}" alt={gm.caption || 'Client gym photo'} loading="lazy" />
                {/if}
                {#if gm.caption}
                  <figcaption class="muted">{gm.caption}</figcaption>
                {/if}
              </figure>
            {/each}
          </div>
        {/if}
      </section>
    {/if}

    <!-- Prominent Trainer Client AI Intake Review Queue -->
    <section class="mwap-card stack review-queue-card">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">AI Review Queue ({pendingSubmissions.length})</h2>
      </div>

      {#if pendingSubmissions.length === 0}
        <p class="muted" style="margin:0;">No pending reviews.</p>
      {:else}
        <div class="stack">
          {#each pendingSubmissions as sub (sub.id)}
            {@const draft = reviewDrafts[sub.id]}
            {#if draft}
              <article class="review-item stack">
                <div class="row" style="justify-content:space-between;">
                  <div class="row">
                    <strong>{sub.ai_suggested_name}</strong>
                    <span class="pill">{sub.ai_suggested_category}</span>
                    <span class="pill pill-accent">{Math.round(sub.confidence * 100)}% AI confidence</span>
                    <span class="pill">Client: {sub.client_name ?? clientNameFor(sub.client_id)}</span>
                  </div>
                  {#if sub.matched_equipment_name}
                    <span class="pill pill-match">
                      Suggested Match: {sub.matched_equipment_name} ({sub.matched_scope ?? 'catalog'})
                    </span>
                  {:else}
                    <span class="pill">New Draft Equipment</span>
                  {/if}
                </div>

                {#if sub.client_notes}
                  <p class="muted" style="margin:0;">Client note: "{sub.client_notes}"</p>
                {/if}

                {#if sub.media_asset_ids?.length}
                  <div class="photo-strip">
                    {#each sub.media_asset_ids as assetId (assetId)}
                      <figure class="photo-tile">
                        <img src={`/api/media/${encodeURIComponent(assetId)}`} alt={`Client gym upload for ${sub.ai_suggested_name}`} loading="lazy" />
                        <figcaption class="muted">Client upload</figcaption>
                      </figure>
                    {/each}
                  </div>
                {/if}

                <div class="grid-3">
                  <label class="field">
                    <span>Equipment Name</span>
                    <input class="mwap-input" bind:value={draft.name} />
                  </label>
                  <label class="field">
                    <span>Category</span>
                    <select class="mwap-input" bind:value={draft.category}>
                      {#each CATEGORIES as cat (cat)}
                        <option value={cat}>{cat}</option>
                      {/each}
                    </select>
                  </label>
                  <label class="field">
                    <span>Details / Weight Range</span>
                    <input class="mwap-input" bind:value={draft.details} />
                  </label>
                </div>

                <div class="grid-3">
                  <label class="field">
                    <span>Merge Into Existing Equipment</span>
                    <select class="mwap-input" bind:value={draft.targetEquipmentId}>
                      <option value="">-- Select catalog item to merge --</option>
                      {#each catalog as cat (cat.id)}
                        <option value={cat.id}>{cat.name} ({cat.scope})</option>
                      {/each}
                    </select>
                  </label>
                  <label class="field">
                    <span>Brand Label (for attached photo)</span>
                    <input class="mwap-input" placeholder="e.g. Bowflex, Rogue, Life Fitness" bind:value={draft.brand} />
                  </label>
                  <label class="field">
                    <span>New Item Scope (if approving new)</span>
                    <select class="mwap-input" bind:value={draft.scope}>
                      <option value="private">Private</option>
                      <option value="global">Global</option>
                    </select>
                  </label>
                </div>

                <div class="row" style="justify-content:space-between;">
                  <div class="row">
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      disabled={decidingId === sub.id || !draft.targetEquipmentId}
                      onclick={() => decideSubmission(sub, 'merge')}
                    >
                      Merge &amp; Attach Photo
                    </button>
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={decidingId === sub.id}
                      onclick={() => decideSubmission(sub, 'approve_new')}
                    >
                      Approve as New ({draft.scope === 'global' ? 'Global' : 'Private'})
                    </button>
                  </div>
                  <div class="row">
                    <button
                      type="button"
                      class="mwap-btn"
                      disabled={decidingId === sub.id}
                      onclick={() => decideSubmission(sub, 'reject')}
                    >
                      Decline
                    </button>
                    <button
                      type="button"
                      class="mwap-btn btn-danger"
                      disabled={decidingId === sub.id}
                      onclick={() => decideSubmission(sub, 'delete')}
                    >
                      Delete
                    </button>
                  </div>
                </div>
              </article>
            {/if}
          {/each}
        </div>
      {/if}
    </section>

    <!-- Scoped Client Confirmed Equipment -->
    {#if scopeStore.selectedClient || clientItems.length > 0}
      <section class="mwap-card stack">
        <div class="row" style="justify-content:space-between;">
          <h2 style="margin:0;">
            {#if scopeStore.selectedClient}
              {scopeStore.selectedClient.display_name}'s Confirmed Gym Equipment ({clientItems.length})
            {:else}
              Clients' Confirmed Equipment ({clientItems.length})
            {/if}
          </h2>
          {#if scopeStore.selectedClient}
            <label class="mwap-btn" style="cursor:pointer;">
              {scanning ? 'Scanning…' : 'Scan Media for Client'}
              <input type="file" accept="image/*,video/*" capture="environment" multiple onchange={scanGymMedia} hidden disabled={scanning} />
            </label>
          {/if}
        </div>
        {#if clientItems.length === 0}
          <p class="muted" style="margin:0;">No equipment linked.</p>
        {:else}
          <div class="grid-2">
            {#each clientItems as item (item.id)}
              <div class="equip-card">
                <div class="stack" style="gap:0.3rem;">
                  <div class="row">
                    <strong>{item.name}</strong>
                    <span class="pill">{item.category}</span>
                    {#if item.detected_by_ai}
                      <span class="pill">AI Verified</span>
                    {/if}
                    {#if !scopeStore.selectedClient}
                      <span class="pill">{clientNameFor(item.client_id)}</span>
                    {/if}
                  </div>
                  {#if item.details}
                    <p class="muted" style="margin:0;">{item.details}</p>
                  {/if}
                </div>
                <button
                  type="button"
                  class="mwap-btn"
                  onclick={() => deleteCatalogOrClientItem(item.id, `Removed ${item.name} from client equipment.`)}
                >
                  Remove
                </button>
              </div>
            {/each}
          </div>
        {/if}
      </section>
    {/if}

    <!-- Global + Private + Override Catalog -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Equipment Catalog ({filteredCatalog.length})</h2>
        <div class="row">
          <input
            class="mwap-input"
            type="search"
            placeholder="Filter by name, brand, category…"
            bind:value={searchQuery}
          />
          <select class="mwap-input" bind:value={scopeFilter} aria-label="Filter catalog scope">
            <option value="all">All ({catalog.length})</option>
            <option value="global">Global Only</option>
            <option value="private">Private &amp; Overrides</option>
          </select>
        </div>
      </div>

      {#if loading && catalog.length === 0}
        <p class="muted">Loading equipment catalog…</p>
      {:else if filteredCatalog.length === 0}
        <p class="muted">No catalog items match your filter.</p>
      {:else}
        <div class="grid-2">
          {#each filteredCatalog as item (item.id)}
            <article class="catalog-card stack">
              <div class="row" style="justify-content:space-between;align-items:flex-start;">
                <div class="row">
                  <strong>{item.name}</strong>
                  <span class="pill">{item.category}</span>
                  {#if item.scope === 'global'}
                    <span class="pill pill-global">Global</span>
                  {:else if item.scope === 'override'}
                    <span class="pill pill-override">Private Override</span>
                  {:else}
                    <span class="pill">Private</span>
                  {/if}
                </div>
                {#if scopeStore.selectedClient}
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => linkCatalogToSelectedClient(item)}
                  >
                    + Link to Client
                  </button>
                {/if}
              </div>

              {#if item.description}
                <p class="muted" style="margin:0;">{item.description}</p>
              {/if}

              <!-- Multi-Brand Variation Photo Gallery -->
              {#if item.brand_photos?.length}
                <div class="stack" style="gap:0.4rem;">
                  <span class="section-label">Brand &amp; Variation Photos ({item.brand_photos.length})</span>
                  <div class="photo-strip">
                    {#each item.brand_photos as bp, idx (`${item.id}-bp-${idx}`)}
                      <figure class="photo-tile">
                        {#if bp.asset_id}
                          <img src={`/api/media/${encodeURIComponent(bp.asset_id)}`} alt={`${bp.brand} ${item.name}`} loading="lazy" />
                        {:else}
                          <div class="photo-placeholder">{bp.brand}</div>
                        {/if}
                        <figcaption>
                          <strong>{bp.brand}</strong>
                          {#if bp.caption}
                            <span class="muted"> — {bp.caption}</span>
                          {/if}
                        </figcaption>
                      </figure>
                    {/each}
                  </div>
                </div>
              {/if}

              <!-- Trainer Comments -->
              {#if item.comments?.length}
                <div class="stack" style="gap:0.35rem;">
                  <span class="section-label">Trainer Comments ({item.comments.length})</span>
                  {#each item.comments as c (c.id)}
                    <div class="comment-row">
                      <strong>{c.trainer_name}:</strong>
                      <span>{c.text}</span>
                    </div>
                  {/each}
                </div>
              {/if}

              <!-- Action Bar -->
              <div class="row">
                <button type="button" class="mwap-btn" onclick={() => startContribute(item)}>
                  + Brand Photo / Comment
                </button>
                {#if item.scope === 'global' || item.scope === 'override'}
                  <button type="button" class="mwap-btn" onclick={() => startOverride(item)}>
                    {item.scope === 'override' ? 'Edit Private Override' : 'Override Privately'}
                  </button>
                {/if}
                {#if item.scope === 'override'}
                  <button
                    type="button"
                    class="mwap-btn"
                    onclick={() => deleteCatalogOrClientItem(item.id, `Reverted ${item.name} back to Global version.`)}
                  >
                    Revert to Global
                  </button>
                {:else if item.scope === 'private'}
                  <button
                    type="button"
                    class="mwap-btn btn-danger"
                    onclick={() => deleteCatalogOrClientItem(item.id, `Deleted private item ${item.name}.`)}
                  >
                    Delete
                  </button>
                {/if}
              </div>

              <!-- Inline Override Editor -->
              {#if overridingId === item.id}
                <form class="sub-panel stack" onsubmit={(e) => submitOverride(e, item)}>
                  <strong style="font-size:0.9rem;">Private Override (visible only to you)</strong>
                  <input class="mwap-input" required placeholder="Custom name" bind:value={overrideName} />
                  <select class="mwap-input" bind:value={overrideCategory}>
                    {#each CATEGORIES as cat (cat)}
                      <option value={cat}>{cat}</option>
                    {/each}
                  </select>
                  <input class="mwap-input" placeholder="Custom description" bind:value={overrideDescription} />
                  <div class="row">
                    <button type="submit" class="mwap-btn mwap-btn-primary">Save Private Override</button>
                    <button type="button" class="mwap-btn" onclick={() => (overridingId = null)}>Cancel</button>
                  </div>
                </form>
              {/if}

              <!-- Inline Additive Contribution Form -->
              {#if contributingId === item.id}
                <form class="sub-panel stack" onsubmit={(e) => submitContribute(e, item)}>
                  <strong style="font-size:0.9rem;">
                    Add Brand Photo or Trainer Comment {item.scope === 'global' ? '(shared on Global item)' : ''}
                  </strong>
                  <div class="grid-2">
                    <input class="mwap-input" placeholder="Brand (e.g. Rogue, PowerBlock)" bind:value={contribBrand} />
                    <input class="mwap-input" placeholder="Model / Caption" bind:value={contribCaption} />
                  </div>
                  <div class="row">
                    <label class="mwap-btn" style="cursor:pointer;">
                      {uploadingContribPhoto ? 'Uploading…' : contribAssetId ? 'Photo Attached ✓' : 'Upload Brand Photo'}
                      <input type="file" accept="image/*" onchange={handleContribPhotoUpload} hidden disabled={uploadingContribPhoto} />
                    </label>
                    <input
                      class="mwap-input"
                      style="flex:1;min-width:180px;"
                      placeholder="Trainer comment (optional)"
                      bind:value={contribComment}
                    />
                  </div>
                  <div class="row">
                    <button type="submit" class="mwap-btn mwap-btn-primary">Save Contribution</button>
                    <button type="button" class="mwap-btn" onclick={() => (contributingId = null)}>Cancel</button>
                  </div>
                </form>
              {/if}
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {:else}
    <!-- CLIENT VIEW: Dedicated "My Gym" Workspace -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;align-items:center;">
        <div>
          <h1 style="margin:0;">My Gym</h1>
          <p class="muted" style="margin:0.2rem 0 0;">
            Share where you train, available equipment, and photos or walkthrough videos so your trainer can tailor every workout.
          </p>
        </div>
        {#if gymType}
          <span class="pill pill-global">{gymType === 'home' ? 'Home Gym' : 'Commercial Gym'}</span>
        {/if}
      </div>

      <form class="stack" onsubmit={saveMyGymDetails}>
        <div class="row" role="group" aria-label="Gym type">
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={gymType === 'commercial'}
            onclick={() => (gymType = 'commercial')}
          >
            Commercial Gym
          </button>
          <button
            type="button"
            class="mwap-btn"
            class:mwap-btn-primary={gymType === 'home'}
            onclick={() => (gymType = 'home')}
          >
            Home Gym
          </button>
        </div>

        {#if gymType !== 'home'}
          <div class="gym-search-wrap stack" style="gap:0.35rem;">
            <label class="field">
              <span>Search Local Gyms</span>
              <div class="gym-search-input-row">
                <input
                  type="search"
                  class="mwap-input"
                  style="flex:1;width:100%;"
                  placeholder="Search by gym name (e.g. Planet Fitness, YMCA, Gold's Gym)…"
                  bind:value={gymSearchQuery}
                  oninput={handleGymSearchInput}
                  onfocus={() => {
                    if (gymSearchResults.length > 0 || gymSearchHint) gymSearchOpen = true;
                  }}
                  autocomplete="off"
                />
                {#if gymSearchLoading}
                  <span class="muted" style="font-size:0.82rem;white-space:nowrap;">Searching…</span>
                {/if}
              </div>
            </label>
            {#if gymSearchOpen && (gymSearchResults.length > 0 || gymSearchHint)}
              <div class="gym-search-dropdown" role="listbox" aria-label="Local gym search results">
                {#each gymSearchResults as res (`${res.name}-${res.lat}-${res.lng}`)}
                  <button
                    type="button"
                    class="gym-search-option"
                    role="option"
                    aria-selected="false"
                    onclick={() => selectGymSearchResult(res)}
                  >
                    <strong>{res.name}</strong>
                    <span class="muted">{res.address}</span>
                  </button>
                {/each}
                {#if gymSearchHint}
                  <div class="gym-search-empty muted">{gymSearchHint}</div>
                {/if}
              </div>
            {/if}
          </div>
        {/if}

        <div class="grid-2">
          <label class="field">
            <span>Gym Name</span>
            <input
              class="mwap-input"
              placeholder={gymType === 'home' ? 'e.g. Garage Gym, Basement Studio' : 'e.g. Planet Fitness, YMCA'}
              bind:value={gymName}
            />
          </label>
          <label class="field">
            <span>Gym Address</span>
            <input
              class="mwap-input"
              placeholder="Street address, city, state"
              bind:value={gymAddress}
            />
          </label>
        </div>

        <div class="row" style="align-items:center;gap:0.6rem;">
          <button type="button" class="mwap-btn" disabled={locatingGym} onclick={captureGymGPS}>
            {locatingGym ? 'Locating…' : gymLat !== null ? 'Update GPS Pin' : 'Pin Current GPS Location (Optional)'}
          </button>
          {#if gymLat !== null && gymLng !== null}
            <span class="pill pill-match">GPS Pin Saved ({gymLat.toFixed(4)}, {gymLng.toFixed(4)})</span>
          {/if}
        </div>

        <label class="field">
          <span>Gym Notes (optional)</span>
          <textarea
            class="mwap-input"
            rows="2"
            placeholder="Access hours, space constraints, cable attachments, favorite areas…"
            bind:value={gymNotes}
          ></textarea>
        </label>

        <div class="row" style="justify-content:flex-end;">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingGym}>
            {savingGym ? 'Saving…' : 'Save My Gym Details'}
          </button>
        </div>
      </form>
    </section>

    <!-- Gym Photos & Walkthrough Videos (Reusable MediaAttachmentInput: Upload or Record) -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">Gym Photos &amp; Walkthrough Videos ({gymMedia.length})</h2>
      </div>

      <div class="grid-2">
        <div class="sub-panel stack">
          <MediaAttachmentInput
            kind="image"
            label="Add a Gym Photo"
            hint="Upload a photo of your racks, weights, or gym floor."
            bind:value={newGymPhotoAssetId}
            allowRecord={false}
          />
          {#if newGymPhotoAssetId}
            <input
              class="mwap-input"
              placeholder="Caption (optional, e.g. Dumbbell rack)"
              bind:value={newGymPhotoCaption}
            />
            <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => appendMyGymMedia('image')}>
              Save Photo to My Gym
            </button>
          {/if}
        </div>

        <div class="sub-panel stack">
          <MediaAttachmentInput
            kind="video"
            label="Add a Walkthrough Video"
            hint="Upload a video clip or record a quick walkthrough right in the app."
            bind:value={newGymVideoAssetId}
          />
          {#if newGymVideoAssetId}
            <input
              class="mwap-input"
              placeholder="Caption (optional, e.g. Full gym tour)"
              bind:value={newGymVideoCaption}
            />
            <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => appendMyGymMedia('video')}>
              Save Video to My Gym
            </button>
          {/if}
        </div>
      </div>

      {#if gymMedia.length > 0}
        <div class="grid-2">
          {#each gymMedia as gm (gm.id)}
            <article class="equip-card stack">
              {#if gm.kind === 'video'}
                <video controls playsinline src="/api/media/{encodeURIComponent(gm.asset_id)}" class="my-gym-video">
                  <track kind="captions" />
                </video>
              {:else}
                <img
                  src="/api/media/{encodeURIComponent(gm.asset_id)}"
                  alt={gm.caption || 'My Gym photo'}
                  class="my-gym-photo"
                  loading="lazy"
                />
              {/if}
              <div class="row" style="justify-content:space-between;width:100%;">
                <span class="muted">{gm.caption || (gm.kind === 'video' ? 'Walkthrough Video' : 'Gym Photo')}</span>
                <button type="button" class="mwap-btn btn-danger" onclick={() => removeMyGymMedia(gm.id)}>
                  Delete
                </button>
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </section>

    <!-- Available Equipment: Client Inventory + Global Catalog Picker + Custom Add -->
    <section class="mwap-card stack">
      <div class="row" style="justify-content:space-between;">
        <h2 style="margin:0;">My Available Equipment ({clientItems.length})</h2>
      </div>

      {#if clientItems.length === 0}
        <p class="muted" style="margin:0;">Pick equipment from the catalog below or add custom items.</p>
      {:else}
        <div class="grid-2">
          {#each clientItems as item (item.id)}
            <article class="equip-card">
              <div class="stack" style="gap:0.35rem;">
                <div class="row">
                  <strong>{item.name}</strong>
                  <span class="pill">{item.category}</span>
                  {#if item.detected_by_ai}
                    <span class="pill pill-match">AI Matched</span>
                  {/if}
                </div>
                {#if item.details}
                  <p class="muted" style="margin:0;">{item.details}</p>
                {/if}
              </div>
              <button type="button" class="mwap-btn btn-danger" onclick={() => removeMyGymEquipment(item.id)}>
                Remove
              </button>
            </article>
          {/each}
        </div>
      {/if}

      <form class="sub-panel stack" onsubmit={addCustomItemToMyGym}>
        <strong style="font-size:0.92rem;">Add Custom Equipment</strong>
        <div class="grid-3">
          <input class="mwap-input" required placeholder="Equipment name (e.g. Sandbag)" bind:value={customEquipName} />
          <select class="mwap-input" bind:value={customEquipCategory}>
            {#each CATEGORIES as cat (cat)}
              <option value={cat}>{cat}</option>
            {/each}
          </select>
          <input class="mwap-input" placeholder="Details / weights (optional)" bind:value={customEquipDetails} />
        </div>
        <div class="row" style="justify-content:flex-end;">
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={addingMyEquip || !customEquipName.trim()}>
            + Add Custom Item
          </button>
        </div>
      </form>

      <div class="stack" style="gap:0.5rem;">
        <div class="row" style="justify-content:space-between;">
          <strong style="font-size:0.92rem;">Pick from Equipment Catalog</strong>
          <input
            class="mwap-input"
            style="max-width:240px;"
            placeholder="Filter catalog…"
            bind:value={myGymCatalogSearch}
          />
        </div>
        <div class="catalog-chip-grid">
          {#each clientCatalogMatches as cat (cat.id)}
            {@const added = hasCatalogItemInMyGym(cat.id)}
            <button
              type="button"
              class="mwap-btn catalog-pick-btn"
              class:mwap-btn-primary={added}
              disabled={added || addingMyEquip}
              onclick={() => addCatalogItemToMyGym(cat)}
            >
              <span>{cat.name}</span>
              <span class="muted" style="font-size:0.75rem;">{added ? '✓ Added' : '+ Add'}</span>
            </button>
          {/each}
        </div>
      </div>
    </section>

    <!-- Optional AI Gym Equipment Scanner -->
    <section class="mwap-card stack">
      <h2 style="margin:0;">AI Equipment Scanner (Optional)</h2>
      <div class="row">
        <input
          class="mwap-input"
          style="flex:1;min-width:220px;"
          placeholder="Optional note (e.g. Home garage gym or Planet Fitness)"
          bind:value={scanNotes}
        />
        <label class="mwap-btn" style="cursor:pointer;">
          {scanning ? 'Analyzing Gym Media…' : 'Scan Photos / Video with AI'}
          <input
            type="file"
            accept="image/*,video/*"
            capture="environment"
            multiple
            onchange={scanGymMedia}
            hidden
            disabled={scanning}
          />
        </label>
      </div>
      {#if submissions.length > 0}
        <div class="grid-2">
          {#each submissions as sub (sub.id)}
            <article class="equip-card">
              <div class="stack" style="gap:0.3rem;">
                <div class="row">
                  <strong>{sub.ai_suggested_name}</strong>
                  <span class="pill">{sub.ai_suggested_category}</span>
                  <span
                    class="pill"
                    class:pill-accent={sub.status === 'pending'}
                    class:pill-match={sub.status === 'approved' || sub.status === 'merged'}
                  >
                    {submissionStatusLabel(sub.status)}
                  </span>
                </div>
                {#if sub.ai_suggested_details}
                  <p class="muted" style="margin:0;">{sub.ai_suggested_details}</p>
                {/if}
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .equip-card,
  .catalog-card,
  .review-item {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface-2);
    border: 1px solid var(--border-subtle);
  }
  .equip-card {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .review-queue-card {
    border-color: var(--accent);
  }
  .sub-panel {
    padding: 0.85rem;
    border-radius: var(--r-md);
    background: var(--surface);
    border: 1px solid var(--border);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
    font-weight: 500;
  }
  .section-label {
    font-size: 0.78rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-muted);
  }
  .photo-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem;
  }
  .photo-tile {
    margin: 0;
    width: 132px;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.78rem;
  }
  .photo-tile img {
    width: 132px;
    height: 92px;
    object-fit: cover;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: var(--surface);
  }
  .photo-placeholder {
    width: 132px;
    height: 92px;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--r-md);
    border: 1px dashed var(--border);
    background: var(--surface);
    font-size: 0.8rem;
    color: var(--text-muted);
    text-align: center;
    padding: 0.4rem;
    box-sizing: border-box;
  }
  .comment-row {
    font-size: 0.86rem;
    padding: 0.4rem 0.6rem;
    border-radius: var(--r-md);
    background: var(--surface);
    border: 1px solid var(--border-subtle);
  }
  .pill-accent {
    background: var(--accent);
    color: var(--accent-ink);
    border-color: var(--accent);
  }
  .pill-global {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pill-override {
    border-color: var(--text-muted);
  }
  .pill-match {
    border-color: var(--accent);
    color: var(--accent);
  }
  .btn-danger {
    color: var(--danger);
    border-color: var(--danger);
  }
  .alert-error {
    border-color: var(--danger);
    color: var(--danger);
  }
  .alert-status {
    border-color: var(--accent);
  }
  .my-gym-photo,
  .my-gym-video {
    width: 100%;
    max-height: 220px;
    object-fit: cover;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: #0d1117;
  }
  .gym-video-tile {
    width: 132px;
    height: 92px;
    object-fit: cover;
    border-radius: var(--r-md);
    border: 1px solid var(--border);
    background: #0d1117;
  }
  .catalog-chip-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }
  .catalog-pick-btn {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    min-height: 34px;
    padding: 0.25rem 0.65rem;
    font-size: 0.85rem;
  }
  .gym-search-wrap {
    position: relative;
    min-width: 0;
    max-width: 100%;
  }
  .gym-search-input-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    min-width: 0;
    max-width: 100%;
  }
  .gym-search-dropdown {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: var(--surface);
    box-shadow: var(--shadow-md);
    max-height: 260px;
    overflow-y: auto;
    z-index: 20;
  }
  .gym-search-option {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.15rem;
    width: 100%;
    padding: 0.6rem 0.8rem;
    border: none;
    border-bottom: 1px solid var(--border-subtle);
    background: transparent;
    color: var(--text);
    text-align: left;
    cursor: pointer;
    box-sizing: border-box;
  }
  .gym-search-option:last-child {
    border-bottom: none;
  }
  .gym-search-option:hover,
  .gym-search-option:focus-visible {
    background: var(--hover);
  }
  .gym-search-empty {
    padding: 0.65rem 0.8rem;
    font-size: 0.85rem;
  }
</style>
