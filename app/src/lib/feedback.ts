// Log upload and feedback (server: POST /api/logs, /api/feedback). Uploaded logs land on the server as
// $DATA_DIR/logs/<id>.log so a problem on the phone can be read without it.
// At launch, if the previous session ended abnormally (lib/log.ts session marker), its log is uploaded once,
// automatically, and the user sees the log id in a toast.
import { AppState, Platform } from "react-native";
import * as Application from "expo-application";
import * as Device from "expo-device";
import { collectLogs, logger, markSession, previousSession, sessionId } from "@/lib/log";
import { authHeaders } from "@/lib/api";
import { getSettings } from "@/lib/settings";
import { runningLabel } from "@/lib/updates";

const log = logger("feedback");

export async function uploadLogs(reason: string, extra: Record<string, unknown> = {}): Promise<string> {
  const text = await collectLogs(3);
  const meta = {
    reason, session: sessionId, ...extra,
    app: Application.nativeApplicationVersion ?? "web", build: Application.nativeBuildVersion ?? "", running: runningLabel(),
    device: Device.modelName ?? Platform.OS, os: `${Platform.OS} ${Device.osVersion ?? ""}`.trim(),
  };
  const res = await fetch(`${getSettings().server}/api/logs`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders() },
    body: JSON.stringify({ log: text, meta }),
  });
  if (!res.ok) throw new Error(`上传日志失败（HTTP ${res.status}）`);
  const { id } = (await res.json()) as { id: string };
  log.info("log uploaded", { id, reason, bytes: text.length });
  return id;
}

let started = false;

// Call once at launch: reads how the previous session ended, then tracks this one.
// Returns the id of an automatic upload (or null) so the caller can tell the user.
export async function startSessionTracking(): Promise<{ logId: string; state: string } | null> {
  if (started || Platform.OS === "web") return null;
  started = true;
  const prev = previousSession();
  markSession("active");
  AppState.addEventListener("change", (s) => markSession(s === "active" ? "active" : "background"));
  // "reloading": the previous run restarted itself into an update (lib/updates.ts restartToApply), not a crash
  if (!prev || prev.state === "background" || prev.state === "reloading") return null;
  log.warn("previous session ended abnormally", prev);
  try {
    const logId = await uploadLogs(prev.state === "crashed" ? "上次运行出错退出（JS）" : "上次运行异常退出", { previous: prev });
    return { logId, state: prev.state };
  } catch (e) {
    log.warn("auto log upload failed", e);
    return null;
  }
}
