export default function SignIn() {
  return (
    <div className="card" style={{ maxWidth: 460, margin: "48px auto" }}>
      <h1>Sign in</h1>
      <p className="sub">
        Catena Audit keeps a tamper-evident record of who did what in your apps. Sign in to register an app and get
        its API key.
      </p>
      {/* A plain link: the OAuth flow is a full-page redirect. */}
      <a className="button primary" href="/auth/github/login">Sign in with GitHub</a>
      <p className="hint" style={{ marginTop: 16 }}>
        Your workspace is created on first sign-in. We only read your public GitHub profile.
      </p>
    </div>
  );
}
