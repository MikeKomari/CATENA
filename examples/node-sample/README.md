# node-sample

Sends four realistic audit events (failed login, login, settings change, invoice delete) with `@mikekomari/catena`.

```bash
npm install
```

```bash
CATENA_API_KEY=ctn_test_... CATENA_ENDPOINT=http://localhost:8080 npm start
```

Prints `sent=4 duplicates=0 dropped=0 still_queued=0` and exits 0 on success. `make demo` at the repo root runs it against the local stack.
