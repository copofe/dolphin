import { Loading as SuspenseBoundary, Show, createEffect, createSignal, lazy, onCleanup } from "solid-js";
import { render } from "@solidjs/web";
import { createRouter, useNavigate } from "@solidjs/router";
import "./style.css";
import { ThemeProvider, Toaster, toast } from "./ui";
import { api, type AuthState } from "./lib/api";
import { queryClient, useQuery } from "./lib/query";
import { queryKeys } from "./lib/queryKeys";
import { AppShell } from "./components/AppShell";
import { LoadError, Loading, PageBoundary } from "./components/RequestState";

const Login = lazy(() => import("./components/Login"));
const Providers = lazy(() => import("./features/providers/ProvidersPage"));
const Plugins = lazy(() => import("./features/plugins/PluginsPage"));
const Playground = lazy(() => import("./features/playground/PlaygroundPage"));
const VoiceLibrary = lazy(() => import("./features/playground/VoiceLibraryPage"));
const VoiceCustomize = lazy(() => import("./features/playground/VoiceCustomizePage"));
const ASRStudio = lazy(() => import("./features/playground/ASRStudioPage"));
const Routes = lazy(() => import("./features/routes/RoutesPage"));
const Keys = lazy(() => import("./features/keys/KeysPage"));
const Usage = lazy(() => import("./features/usage/UsagePage"));
const System = lazy(() => import("./features/system/SystemPage"));
const UiKit = import.meta.env.DEV ? lazy(() => import("./features/ui-kit/UiKitPage")) : null;

const sessionKey = queryKeys.session();

function endSession() {
  queryClient.removeQueries({ predicate: (key) => key[0] !== "session" });
  queryClient.setQueryData<AuthState>(sessionKey, { authenticated: false, needs_setup: false });
}

function RedirectToProviders() {
  const navigate = useNavigate();
  createEffect(
    () => true,
    () => {
      navigate("/admin/providers", { replace: true });
    },
  );
  return <Loading />;
}

const AppRouter = createRouter({
  base: "/admin",
  routes: [
    { path: "/providers", component: () => <Providers /> },
    { path: "/plugins", component: () => <Plugins /> },
    { path: "/playground", component: () => <Playground /> },
    { path: "/voices", component: () => <VoiceLibrary /> },
    { path: "/voices/new", component: () => <VoiceCustomize /> },
    { path: "/asr", component: () => <ASRStudio /> },
    { path: "/keys", component: () => <Keys /> },
    { path: "/usage", component: () => <Usage /> },
    { path: "/routes", component: () => <Routes /> },
    { path: "/system", component: () => <System /> },
    ...(UiKit ? [{ path: "/ui-kit", component: () => <UiKit /> }] : []),
    { path: "*all", component: () => <RedirectToProviders /> },
  ],
});

function App() {
  const authQuery = useQuery({
    queryKey: () => sessionKey,
    queryFn: () => api.authMe(),
  });
  const [loggingOut, setLoggingOut] = createSignal(false);

  const verify = () => {
    queryClient.removeQueries({ predicate: (key) => key[0] !== "session" });
    void authQuery.refetch();
  };
  window.addEventListener("vg-session-expired", verify);
  onCleanup(() => window.removeEventListener("vg-session-expired", verify));

  return (
    <Show
      when={authQuery.data()}
      fallback={
        <main class="mx-auto grid min-h-dvh max-w-md items-center px-5">
          <Show
            when={authQuery.isError()}
            fallback={<Loading />}
          >
            <LoadError message="无法连接管理服务" retry={() => void authQuery.refetch()} />
          </Show>
        </main>
      }
    >
      {(auth) => (
        <Show
          when={auth().authenticated}
          fallback={
            <SuspenseBoundary fallback={<Loading />}>
              <Login
                needsSetup={auth().needs_setup}
                onAuthenticated={(username) =>
                  queryClient.setQueryData<AuthState>(sessionKey, {
                    authenticated: true,
                    needs_setup: false,
                    username,
                  })
                }
              />
            </SuspenseBoundary>
          }
        >
          <AppRouter>
            {(routeProps) => (
              <AppShell
                username={auth().username || "admin"}
                loggingOut={loggingOut()}
                onLogout={async () => {
                  setLoggingOut(true);
                  try {
                    await api.authLogout();
                    endSession();
                  } catch {
                    toast.error("退出失败，请检查连接后重试");
                  } finally {
                    setLoggingOut(false);
                  }
                }}
              >
                <SuspenseBoundary fallback={<Loading />}>{routeProps.children}</SuspenseBoundary>
              </AppShell>
            )}
          </AppRouter>
        </Show>
      )}
    </Show>
  );
}

render(
  () => (
    <ThemeProvider>
      <PageBoundary>
        <SuspenseBoundary
          fallback={
            <div class="mx-auto max-w-sm pt-32">
              <Loading />
            </div>
          }
        >
          <App />
        </SuspenseBoundary>
      </PageBoundary>
      <Toaster />
    </ThemeProvider>
  ),
  document.getElementById("root")!,
);
