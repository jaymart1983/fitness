<script lang="ts">
  let status = $state('Loading…');
  $effect(() => {
    fetch('/api/me', { credentials: 'same-origin' })
      .then((r) => r.json())
      .then((d) => {
        status = d.authenticated ? 'Signed in as ' + d.user.email : 'Not signed in';
      })
      .catch(() => {
        status = 'Offline';
      });
  });
</script>

<main>
  <h1>Fitness</h1>
  <p>{status}</p>
  <p><a href="/auth/google/start?next=/">Sign in with Google</a></p>
</main>
