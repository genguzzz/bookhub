// Sign in, or create the admin account when the server has no user yet.
import { useEffect, useState } from "react";
import { api, ApiError } from "@/api";
import { Button, Field } from "@/ui/kit";

export function Login() {
  const [setup, setSetup] = useState<boolean | null>(null);
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [pass2, setPass2] = useState("");
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    api.authState().then(
      (s) => setSetup(s.setupRequired),
      (e) => setErr(`未能连接书库：${(e as Error).message}`),
    );
  }, []);
  const next = new URLSearchParams(location.search).get("next") || "/";
  const go = async () => {
    setErr(null);
    if (!user.trim() || !pass) return setErr("请填写用户名和密码");
    if (setup && pass !== pass2) return setErr("两次输入的密码不一样");
    try {
      if (setup) await api.setup(user.trim(), pass, "网页");
      else await api.login(user.trim(), pass, "网页");
      location.assign(next.startsWith("/") && !next.startsWith("//") ? next : "/");
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 401 ? "用户名或密码不对" : (e as Error).message);
    }
  };
  return (
    <div className="login">
      <form
        className="card"
        onSubmit={(e) => {
          e.preventDefault();
        }}
      >
        <div className="brand">
          <img className="logo" src="/icon-192.png" alt="" />书库
        </div>
        <p className="lead">{setup ? "第一次使用：创建管理员账号" : "登录后继续阅读"}</p>
        <Field label="用户名">
          <input className="input" autoComplete="username" value={user} onChange={(e) => setUser(e.target.value)} autoFocus />
        </Field>
        <Field label="密码">
          <input className="input" type="password" autoComplete={setup ? "new-password" : "current-password"} value={pass} onChange={(e) => setPass(e.target.value)} onKeyDown={(e) => e.key === "Enter" && !setup && go()} />
        </Field>
        {setup ? (
          <Field label="再输入一次密码">
            <input className="input" type="password" autoComplete="new-password" value={pass2} onChange={(e) => setPass2(e.target.value)} onKeyDown={(e) => e.key === "Enter" && go()} />
          </Field>
        ) : null}
        {err ? <div className="errbox" style={{ marginBottom: 14 }}>{err}</div> : null}
        <Button kind="primary" size="lg" style={{ width: "100%" }} disabled={setup === null} onClick={go}>
          {setup ? "创建并登录" : "登录"}
        </Button>
      </form>
    </div>
  );
}
