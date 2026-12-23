import { Show, createEffect, createSignal } from "solid-js";
import { Button, DolphinIcon, Input, SecretInput, ThemeToggle } from "../ui";
import { api, ApiError } from "../lib/api";

export interface LoginProps {
  needsSetup: boolean;
  onAuthenticated: (username: string) => void;
}

interface FieldErrors {
  username?: string;
  password?: string;
  confirm?: string;
}

// @elyx design/screens/login.elyx#LoginLight
export default function Login(props: LoginProps) {
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [confirm, setConfirm] = createSignal("");
  const [errors, setErrors] = createSignal<FieldErrors>({});
  const [announcement, setAnnouncement] = createSignal("");
  const [busy, setBusy] = createSignal(false);

  let formRef: HTMLFormElement | undefined;

  function focusField(id: string) {
    formRef?.querySelector<HTMLInputElement>(`#${id}`)?.focus();
  }

  function showFieldError(field: keyof FieldErrors, id: string, msg: string) {
    setErrors({ [field]: msg });
    setAnnouncement("");
    queueMicrotask(() => setAnnouncement(msg));
    focusField(id);
  }

  createEffect(
    () => props.needsSetup,
    (needs) => {
      document.title = (needs ? "创建管理员" : "登录") + " · Dolphin";
      setErrors({});
      setAnnouncement("");
    },
  );

  function clearError(field: keyof FieldErrors) {
    if (!errors()[field]) return;
    setErrors((prev) => ({ ...prev, [field]: undefined }));
    setAnnouncement("");
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const user = username().trim();
    if (!user) {
      showFieldError("username", "vg-user", "请输入用户名");
      return;
    }
    if (props.needsSetup) {
      if (password().length < 12) {
        showFieldError("password", "vg-pass", "密码至少 12 位");
        return;
      }
      if (password() !== confirm()) {
        showFieldError("confirm", "vg-confirm", "两次输入的密码不一致");
        return;
      }
    } else if (!password()) {
      showFieldError("password", "vg-pass", "请输入密码");
      return;
    }

    setErrors({});
    setAnnouncement("");
    setBusy(true);
    try {
      const res = props.needsSetup
        ? await api.authSetup(user, password())
        : await api.authLogin(user, password());
      props.onAuthenticated(res.username);
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : "操作失败，请重试";
      showFieldError("password", "vg-pass", msg);
    } finally {
      setBusy(false);
    }
  }

  const passMessage = () =>
    errors().password || (props.needsSetup ? "至少 12 位" : undefined);

  return (
    <main class="flex min-h-dvh flex-col justify-between bg-canvas px-6 py-5 sm:px-7">
      <header class="flex h-8 shrink-0 items-center justify-end">
        <ThemeToggle variant="compact" />
      </header>

      <div class="flex flex-1 items-center justify-center">
        <div class="flex w-full max-w-[344px] flex-col gap-6">
          <div class="flex flex-col items-center gap-3.5">
            <span class="grid size-10 place-items-center rounded-[10px] bg-[var(--dial-inverse)] text-[var(--dial-inverse-fg)]">
              <DolphinIcon size={24} />
            </span>
            <h1 class="text-[20px] font-semibold tracking-[-0.02em] text-[var(--dial-text-root)]">
              {props.needsSetup ? "创建管理员" : "登录 Dolphin"}
            </h1>
          </div>

          <form ref={formRef} novalidate onSubmit={(e) => void submit(e)} class="flex flex-col">
            <div class="flex flex-col">
              <div class="flex flex-col gap-1.5">
                <label
                  for="vg-user"
                  class="text-xs font-medium text-[var(--dial-text-label)]"
                >
                  用户名
                </label>
                <Input
                  id="vg-user"
                  name="username"
                  required
                  invalid={Boolean(errors().username)}
                  aria-invalid={errors().username ? "true" : "false"}
                  aria-describedby={errors().username ? "vg-user-msg" : undefined}
                  autocomplete="username"
                  autocorrect="off"
                  autocapitalize="none"
                  spellcheck={false}
                  enterkeyhint="next"
                  class="h-10"
                  value={username()}
                  onInput={(e) => {
                    setUsername(e.currentTarget.value);
                    clearError("username");
                  }}
                />
              </div>
              <div class="h-6 pt-1">
                <Show when={errors().username}>
                  {(msg) => (
                    <p
                      id="vg-user-msg"
                      class="text-xs leading-4 text-[var(--dial-error)]"
                    >
                      {msg()}
                    </p>
                  )}
                </Show>
              </div>
            </div>

            <div class="flex flex-col">
              <div class="flex flex-col gap-1.5">
                <label
                  for="vg-pass"
                  class="text-xs font-medium text-[var(--dial-text-label)]"
                >
                  密码
                </label>
                <SecretInput
                  id="vg-pass"
                  name="password"
                  required
                  invalid={Boolean(errors().password)}
                  aria-invalid={errors().password ? "true" : "false"}
                  aria-describedby={passMessage() ? "vg-pass-msg" : undefined}
                  autoComplete={props.needsSetup ? "new-password" : "current-password"}
                  enterkeyhint={props.needsSetup ? "next" : "done"}
                  toggleLabel="密码可见性"
                  class="h-10"
                  value={password()}
                  onValueChange={(v) => {
                    setPassword(v);
                    clearError("password");
                  }}
                />
              </div>
              <div class="h-6 pt-1">
                <Show
                  when={errors().password}
                  fallback={
                    <Show when={props.needsSetup}>
                      <p
                        id="vg-pass-msg"
                        class="text-xs leading-4 text-[var(--dial-text-tertiary)]"
                      >
                        至少 12 位
                      </p>
                    </Show>
                  }
                >
                  {(msg) => (
                    <p
                      id="vg-pass-msg"
                      class="text-xs leading-4 text-[var(--dial-error)]"
                    >
                      {msg()}
                    </p>
                  )}
                </Show>
              </div>
            </div>

            <Show when={props.needsSetup}>
              <div class="flex flex-col">
                <div class="flex flex-col gap-1.5">
                  <label
                    for="vg-confirm"
                    class="text-xs font-medium text-[var(--dial-text-label)]"
                  >
                    确认密码
                  </label>
                  <SecretInput
                    id="vg-confirm"
                    name="confirm"
                    required
                    invalid={Boolean(errors().confirm)}
                    aria-invalid={errors().confirm ? "true" : "false"}
                    aria-describedby={errors().confirm ? "vg-confirm-msg" : undefined}
                    autoComplete="new-password"
                    enterkeyhint="done"
                    toggleLabel="确认密码可见性"
                    class="h-10"
                    value={confirm()}
                    onValueChange={(v) => {
                      setConfirm(v);
                      clearError("confirm");
                    }}
                  />
                </div>
                <div class="h-6 pt-1">
                  <Show when={errors().confirm}>
                    {(msg) => (
                      <p
                        id="vg-confirm-msg"
                        class="text-xs leading-4 text-[var(--dial-error)]"
                      >
                        {msg()}
                      </p>
                    )}
                  </Show>
                </div>
              </div>
            </Show>

            <p aria-live="polite" class="sr-only">
              {announcement()}
            </p>

            <Button type="submit" variant="primary" size="lg" class="w-full" loading={busy()}>
              {props.needsSetup ? "创建并登录" : "登录"}
            </Button>
          </form>
        </div>
      </div>

      <div class="h-8 shrink-0" aria-hidden="true" />
    </main>
  );
}
