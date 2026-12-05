// The signed-in user, loaded once; pages read it with useMe().
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import type { User } from "@shared/api-types";
import { api } from "@/api";
import { connectEvents } from "@/api/events";

const Ctx = createContext<{ me: User; setMe: (u: User | null) => void } | null>(null);

// The signed-in user for this page session: the gate wraps every route once (App.tsx), and a remount (none is
// expected) starts from it instead of a blank check.
let known: User | undefined;

export function AuthGate({ children, fallback }: { children: ReactNode; fallback: ReactNode }) {
  const [me, setMe] = useState<User | null | undefined>(known);
  useEffect(() => {
    api.me().then(
      (u) => {
        known = u;
        setMe(u);
        connectEvents();
      },
      () => setMe(null), // 401 redirects to /login through the api client
    );
  }, []);
  if (me === undefined) return <>{fallback}</>;
  if (me === null) return null;
  return <Ctx.Provider value={{ me, setMe: (u) => setMe(u) }}>{children}</Ctx.Provider>;
}

export function useMe(): User {
  const c = useContext(Ctx);
  if (!c) throw new Error("useMe outside AuthGate");
  return c.me;
}

export const isAdmin = (u: User) => u.role === "admin";
