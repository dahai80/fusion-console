import { useEffect, useState } from "react";
import { Terminal } from "lucide-react";
import { api } from "../api";
import { Button, Card, Input } from "../components/ui";

import { tl } from "../i18n";
export default function Login({ onDone }: { onDone: (u: string) => void }) {
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [hint, setHint] = useState("");

  // Local convenience: when the admin still runs the factory password and the
  // request is local, prefill both fields (server refuses to answer for
  // non-loopback sessions).
  useEffect(() => {
    api.authHint().then((h) => {
      setUser(h.user || "admin");
      if (h.factory_default) {
        setPassword("fusion-admin-2026");
        setHint(tl("已填入出厂密码"));
      }
    }).catch(() => setUser("admin"));
  }, []);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    try {
      const r = await api.login(user, password);
      onDone(r.user);
    } catch (ex) {
      const msg = (ex as Error).message;
      setErr(/401|unauthori[sz]ed|invalid|incorrect/i.test(msg) ? tl("用户名或密码不对") : msg);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex h-screen items-center justify-center bg-zinc-50 dark:bg-zinc-950 p-4">
      <Card className="w-full max-w-sm p-6">
        <div className="mb-4 flex items-center gap-2">
          <Terminal size={20} className="text-indigo-500" />
          <h1 className="text-lg font-semibold">fusion-console</h1>
        </div>
        <form onSubmit={submit} className="space-y-3">
          <Input value={user} onChange={(e) => setUser(e.target.value)} placeholder={tl("用户名")} aria-label={tl("用户名")} autoFocus
            name="username" autoComplete="username" autoCapitalize="none" autoCorrect="off" spellCheck={false} />
          <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={tl("密码")} aria-label={tl("密码")}
            name="password" autoComplete="current-password" />
          {err && <p className="text-sm text-red-500">{err}</p>}
          {hint && <p className="text-xs text-zinc-400">{hint}</p>}
          <Button type="submit" disabled={busy || !password} className="w-full">{busy ? tl("登录中…") : tl("登录")}</Button>
        </form>
      </Card>
    </div>
  );
}
