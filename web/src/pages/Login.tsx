// Sign in (name or email), register with an invite code (`?invite=CODE` opens the form with it filled in), or create
// the admin account when the server has no user yet.
import { useEffect, useState } from "react";
import { api, ApiError } from "@/api";
import { Button, Field } from "@/ui/kit";

type Mode = "login" | "register";

export function Login() {
  const params = new URLSearchParams(location.search);
  const invite = params.get("invite") ?? "";
  const [setup, setSetup] = useState<boolean | null>(null);
  const [mode, setMode] = useState<Mode>(invite ? "register" : "login");
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [pass2, setPass2] = useState("");
  const [code, setCode] = useState(invite);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    api.authState().then(
      (s) => setSetup(s.setupRequired),
      (e) => setErr(`未能连接书库：${(e as Error).message}`),
    );
  }, []);
  const [sso, setSso] = useState(""); // what its button says, when the server has one set up
  useEffect(() => {
    fetch("/api/auth/sso").then((r) => (r.ok ? r.json() : null)).then((v) => v?.enabled && setSso(v.name ? `使用 ${v.name} 登录` : "统一登录"), () => {});
  }, []);
  const next = params.get("next") || "/";
  const register = mode === "register" && !setup;
  const switchTo = (m: Mode) => {
    setMode(m);
    setErr(null);
  };
  const go = async () => {
    setErr(null);
    if (register) {
      if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(user.trim())) return setErr("请填写正确的邮箱");
      if (pass.length < 8) return setErr("密码至少 8 位");
      if (!code.trim()) return setErr("请填写邀请码");
    } else {
      if (!user.trim() || !pass) return setErr(setup ? "请填写用户名和密码" : "请填写用户名或邮箱，以及密码");
      if (setup && pass !== pass2) return setErr("两次输入的密码不一样");
    }
    try {
      if (setup) await api.setup(user.trim(), pass, "网页");
      else if (register) await api.register({ email: user.trim(), password: pass, inviteCode: code.trim(), device: "网页" });
      else await api.login(user.trim(), pass, "网页");
      location.assign(next.startsWith("/") && !next.startsWith("//") ? next : "/");
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 401 ? "用户名或密码不对" : (e as Error).message);
    }
  };
  const enter = (e: React.KeyboardEvent) => e.key === "Enter" && go();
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
        <p className="lead">{setup ? "第一次使用：创建管理员账号" : register ? "用邀请码注册账号" : "登录后继续阅读"}</p>
        <Field label={setup ? "用户名" : register ? "邮箱" : "用户名或邮箱"}>
          <input
            className="input"
            type={register ? "email" : "text"}
            autoComplete={register ? "email" : "username"}
            value={user}
            onChange={(e) => setUser(e.target.value)}
            autoFocus
          />
        </Field>
        <Field label="密码" help={register ? "至少 8 位" : undefined}>
          <input className="input" type="password" autoComplete={setup || register ? "new-password" : "current-password"} value={pass} onChange={(e) => setPass(e.target.value)} onKeyDown={(e) => !setup && !register && enter(e)} />
        </Field>
        {setup ? (
          <Field label="再输入一次密码">
            <input className="input" type="password" autoComplete="new-password" value={pass2} onChange={(e) => setPass2(e.target.value)} onKeyDown={enter} />
          </Field>
        ) : null}
        {register ? (
          <Field label="邀请码">
            <input className="input mono" style={{ fontSize: 15, letterSpacing: "0.06em" }} autoComplete="off" autoCapitalize="characters" spellCheck={false} placeholder="XXXXX-XXXXX" value={code} onChange={(e) => setCode(e.target.value)} onKeyDown={enter} />
          </Field>
        ) : null}
        {err ? <div className="errbox" style={{ marginBottom: 14 }} role="alert">{err}</div> : null}
        <Button kind="primary" size="lg" style={{ width: "100%" }} disabled={setup === null} onClick={go}>
          {setup ? "创建并登录" : register ? "注册并登录" : "登录"}
        </Button>
        {sso && setup === false && !register ? (
          <Button size="lg" style={{ width: "100%", marginTop: 10 }} onClick={() => location.assign("/api/auth/sso/start")}>
            {sso}
          </Button>
        ) : null}
        {setup === false ? (
          <p className="login-switch">
            {register ? "已有账号？" : "有邀请码？"}
            <button type="button" className="btn ghost sm" onClick={() => switchTo(register ? "login" : "register")}>
              {register ? "登录" : "注册"}
            </button>
          </p>
        ) : null}
      </form>
    </div>
  );
}
