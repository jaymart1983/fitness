<script lang="ts">
  type MediaKind = 'video' | 'audio' | 'image';

  let {
    kind = 'video',
    label = 'Media Attachment',
    value = $bindable(''),
    hint = '',
    disabled = false,
    allowRecord = true
  }: {
    kind?: MediaKind;
    label?: string;
    value?: string;
    hint?: string;
    disabled?: boolean;
    allowRecord?: boolean;
  } = $props();

  let fileInputEl = $state<HTMLInputElement | null>(null);
  let liveVideoEl = $state<HTMLVideoElement | null>(null);

  let uploading = $state(false);
  let recording = $state(false);
  let elapsedSeconds = $state(0);
  let recordedBlob = $state<Blob | null>(null);
  let recordedPreviewUrl = $state('');
  let errorMsg = $state('');

  let mediaStream: MediaStream | null = null;
  let recorder: MediaRecorder | null = null;
  let recordedChunks: Blob[] = [];
  let timerId: ReturnType<typeof setInterval> | null = null;

  const canRecord = $derived(allowRecord && (kind === 'video' || kind === 'audio'));
  const acceptAttr = $derived(
    kind === 'video' ? 'video/*' : kind === 'audio' ? 'audio/*' : 'image/*'
  );

  function formatTimer(totalSec: number): string {
    const mins = Math.floor(totalSec / 60);
    const secs = totalSec % 60;
    return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
  }

  function stopTracks() {
    if (timerId !== null) {
      clearInterval(timerId);
      timerId = null;
    }
    if (mediaStream) {
      for (const track of mediaStream.getTracks()) {
        track.stop();
      }
      mediaStream = null;
    }
    if (liveVideoEl) {
      liveVideoEl.srcObject = null;
    }
  }

  function clearRecordedPreview() {
    if (recordedPreviewUrl) {
      URL.revokeObjectURL(recordedPreviewUrl);
      recordedPreviewUrl = '';
    }
    recordedBlob = null;
    recordedChunks = [];
    elapsedSeconds = 0;
  }

  $effect(() => {
    if (recording && kind === 'video' && liveVideoEl && mediaStream) {
      liveVideoEl.srcObject = mediaStream;
      void liveVideoEl.play().catch(() => {});
    }
  });

  $effect(() => {
    return () => {
      if (recorder && recorder.state !== 'inactive') {
        try {
          recorder.stop();
        } catch {
          // ignore cleanup stop errors
        }
      }
      stopTracks();
      clearRecordedPreview();
    };
  });

  async function uploadBlob(blob: Blob): Promise<string> {
    const resp = await fetch('/api/media/upload', {
      method: 'POST',
      credentials: 'include',
      body: blob
    });
    if (!resp.ok) {
      const txt = await resp.text().catch(() => '');
      throw new Error(txt.trim() || `Upload failed (${resp.status})`);
    }
    const data = (await resp.json()) as { id?: string };
    if (!data.id) {
      throw new Error('Upload succeeded but returned no media ID');
    }
    return data.id;
  }

  async function handleFileSelected(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    errorMsg = '';
    clearRecordedPreview();
    uploading = true;
    try {
      value = await uploadBlob(file);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to upload file';
    } finally {
      uploading = false;
      input.value = '';
    }
  }

  function pickRecorderMimeType(): string {
    if (typeof MediaRecorder === 'undefined' || typeof MediaRecorder.isTypeSupported !== 'function') {
      return '';
    }
    const candidates =
      kind === 'video'
        ? ['video/webm;codecs=vp9,opus', 'video/webm;codecs=vp8,opus', 'video/webm', 'video/mp4']
        : ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg'];
    for (const mime of candidates) {
      if (MediaRecorder.isTypeSupported(mime)) {
        return mime;
      }
    }
    return '';
  }

  function formatDeviceError(err: unknown): string {
    const name = err instanceof Error ? err.name : '';
    const deviceLabel = kind === 'video' ? 'camera and microphone' : 'microphone';
    if (name === 'NotAllowedError' || name === 'PermissionDeniedError') {
      return `Permission denied for ${deviceLabel}. Allow access in your browser settings or upload a file instead.`;
    }
    if (name === 'NotFoundError' || name === 'DevicesNotFoundError') {
      return `No ${deviceLabel} found on this device. You can upload a file instead.`;
    }
    if (name === 'NotReadableError') {
      return `Your ${deviceLabel} is currently in use by another app.`;
    }
    return err instanceof Error ? err.message : `Unable to start ${kind} recording.`;
  }

  async function startRecording() {
    errorMsg = '';
    clearRecordedPreview();
    if (typeof navigator === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
      errorMsg = 'In-app recording requires a secure browser with camera/microphone support. Upload a file instead.';
      return;
    }
    if (typeof MediaRecorder === 'undefined') {
      errorMsg = 'This browser does not support in-app recording. Upload a file instead.';
      return;
    }

    try {
      const constraints =
        kind === 'video' ? { video: true, audio: true } : { audio: true };
      mediaStream = await navigator.mediaDevices.getUserMedia(constraints);
      recordedChunks = [];

      const mimeType = pickRecorderMimeType();
      recorder = mimeType
        ? new MediaRecorder(mediaStream, { mimeType })
        : new MediaRecorder(mediaStream);

      recorder.ondataavailable = (ev: BlobEvent) => {
        if (ev.data && ev.data.size > 0) {
          recordedChunks.push(ev.data);
        }
      };

      recorder.onstop = () => {
        const fallbackMime = kind === 'video' ? 'video/webm' : 'audio/webm';
        const finalMime = recorder?.mimeType || mimeType || fallbackMime;
        const blob = new Blob(recordedChunks, { type: finalMime });
        stopTracks();
        recording = false;
        if (blob.size > 0) {
          recordedBlob = blob;
          recordedPreviewUrl = URL.createObjectURL(blob);
        }
      };

      recorder.onerror = () => {
        stopTracks();
        recording = false;
        errorMsg = 'Recording failed unexpectedly. Please try again or upload a file.';
      };

      recorder.start(250);
      recording = true;
      elapsedSeconds = 0;
      timerId = setInterval(() => {
        elapsedSeconds += 1;
      }, 1000);
    } catch (err) {
      stopTracks();
      recording = false;
      errorMsg = formatDeviceError(err);
    }
  }

  function stopRecording() {
    if (recorder && recorder.state !== 'inactive') {
      recorder.stop();
    } else {
      stopTracks();
      recording = false;
    }
  }

  async function useRecording() {
    if (!recordedBlob || uploading) return;
    errorMsg = '';
    uploading = true;
    try {
      value = await uploadBlob(recordedBlob);
      clearRecordedPreview();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Unable to save recording';
    } finally {
      uploading = false;
    }
  }

  function retakeRecording() {
    clearRecordedPreview();
    void startRecording();
  }

  function removeAttachment() {
    value = '';
    errorMsg = '';
    clearRecordedPreview();
  }

  function triggerFilePicker() {
    fileInputEl?.click();
  }
</script>

<div class="media-input stack">
  <div class="row header-row">
    <span class="media-label">{label}</span>
    {#if value && !recording && !recordedBlob}
      <span class="pill attached-pill">Attached</span>
    {/if}
  </div>

  {#if hint}
    <span class="muted hint-text">{hint}</span>
  {/if}

  <input
    bind:this={fileInputEl}
    type="file"
    accept={acceptAttr}
    class="sr-only-input"
    disabled={disabled || uploading || recording}
    onchange={handleFileSelected}
  />

  {#if errorMsg}
    <div class="media-error" role="alert">{errorMsg}</div>
  {/if}

  {#if recording}
    <div class="recorder-box stack">
      <div class="row rec-status-row">
        <span class="rec-indicator" aria-live="polite">
          <span class="rec-dot" aria-hidden="true"></span>
          Recording {kind === 'video' ? 'Video' : 'Audio'} · {formatTimer(elapsedSeconds)}
        </span>
        <button type="button" class="mwap-btn stop-btn" onclick={stopRecording}>
          Stop
        </button>
      </div>
      {#if kind === 'video'}
        <video bind:this={liveVideoEl} autoplay muted playsinline class="media-preview-video"></video>
      {/if}
    </div>
  {:else if recordedBlob && recordedPreviewUrl}
    <div class="recorder-box stack">
      <div class="muted small-text">Review Recording ({formatTimer(elapsedSeconds)})</div>
      {#if kind === 'video'}
        <video controls playsinline src={recordedPreviewUrl} class="media-preview-video">
          <track kind="captions" />
        </video>
      {:else}
        <audio controls src={recordedPreviewUrl} class="media-preview-audio"></audio>
      {/if}
      <div class="row">
        <button
          type="button"
          class="mwap-btn mwap-btn-primary"
          disabled={uploading || disabled}
          onclick={useRecording}
        >
          {uploading ? 'Uploading…' : 'Use Recording'}
        </button>
        <button type="button" class="mwap-btn" disabled={uploading || disabled} onclick={retakeRecording}>
          Retake
        </button>
        <button type="button" class="mwap-btn" disabled={uploading} onclick={clearRecordedPreview}>
          Discard
        </button>
      </div>
    </div>
  {:else if value}
    <div class="attached-box stack">
      {#if kind === 'video'}
        <video controls playsinline src="/api/media/{encodeURIComponent(value)}" class="media-preview-video">
          <track kind="captions" />
        </video>
      {:else if kind === 'audio'}
        <audio controls src="/api/media/{encodeURIComponent(value)}" class="media-preview-audio"></audio>
      {:else}
        <img src="/api/media/{encodeURIComponent(value)}" alt={label} class="media-preview-img" />
      {/if}
      <div class="row">
        <button
          type="button"
          class="mwap-btn"
          disabled={disabled || uploading}
          onclick={triggerFilePicker}
        >
          {uploading ? 'Uploading…' : 'Replace File'}
        </button>
        {#if canRecord}
          <button
            type="button"
            class="mwap-btn"
            disabled={disabled || uploading}
            onclick={startRecording}
          >
            Record New
          </button>
        {/if}
        <button
          type="button"
          class="mwap-btn remove-btn"
          disabled={disabled || uploading}
          onclick={removeAttachment}
        >
          Remove
        </button>
      </div>
    </div>
  {:else}
    <div class="row actions-row">
      <button
        type="button"
        class="mwap-btn"
        disabled={disabled || uploading}
        onclick={triggerFilePicker}
      >
        {uploading
          ? 'Uploading…'
          : kind === 'video'
            ? 'Upload Video'
            : kind === 'audio'
              ? 'Upload Audio'
              : 'Upload Image'}
      </button>
      {#if canRecord}
        <button
          type="button"
          class="mwap-btn"
          disabled={disabled || uploading}
          onclick={startRecording}
        >
          {kind === 'video' ? 'Record Video' : 'Record Audio'}
        </button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .media-input {
    gap: 0.45rem;
  }
  .header-row {
    justify-content: space-between;
    align-items: center;
  }
  .media-label {
    font-size: 0.85rem;
    font-weight: 600;
  }
  .hint-text,
  .small-text {
    font-size: 0.8rem;
  }
  .sr-only-input {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
  .actions-row {
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  .recorder-box,
  .attached-box {
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    padding: 0.65rem;
    background: var(--surface-2);
    gap: 0.55rem;
  }
  .rec-status-row {
    justify-content: space-between;
    align-items: center;
  }
  .rec-indicator {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    font-weight: 600;
    font-size: 0.88rem;
    color: var(--danger);
  }
  .rec-dot {
    width: 10px;
    height: 10px;
    border-radius: 999px;
    background: var(--danger);
    display: inline-block;
  }
  .media-preview-video {
    width: 100%;
    max-height: 240px;
    border-radius: var(--r-md);
    background: #0d1117;
  }
  .media-preview-audio {
    width: 100%;
    height: 38px;
  }
  .media-preview-img {
    max-width: 200px;
    max-height: 160px;
    border-radius: var(--r-md);
    object-fit: cover;
    border: 1px solid var(--border);
  }
  .attached-pill {
    border-color: var(--accent);
    color: var(--accent);
  }
  .stop-btn,
  .remove-btn {
    border-color: var(--danger);
    color: var(--danger);
  }
  .media-error {
    color: var(--danger);
    font-size: 0.84rem;
    padding: 0.45rem 0.6rem;
    border: 1px solid var(--danger);
    border-radius: var(--r-md);
    background: color-mix(in srgb, var(--danger) 8%, var(--surface));
  }
</style>
