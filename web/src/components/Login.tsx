import { useState, type FormEvent } from "react";
import { AudioLines, ShieldCheck } from "lucide-react";
import { AlertBanner, Button, Card, CardContent, FormField, Input, ThemeToggle } from "../ui";
import { api, ApiError } from "../lib/api";

export interface LoginProps {
  needsSetup: boolean;
  onAuthenticated: (username: string) => void;
}

export function Login({ needsSetup, onAuthenticated }: LoginProps) {
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError("");
    const user = username.trim();
    if (!user) {
      setError("请输入管理员用户名");
      return;
    }
    if (needsSetup) {
      if (password.length < 12) {
        setError("管理员密码长度至少需要 12 位字符");
        return;
      }
      if (password !== confirm) {
        setError("两次输入的密码不一致");
        return;
      }
    } else if (!password) {
      setError("请输入密码");
      return;
    }

    setBusy(true);
    try {
      const res = needsSetup
        ? await api.authSetup(user, password)
        : await api.authLogin(user, password);
      onAuthenticated(res.username);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "操作失败，请重试");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-canvas px-4 py-10">
      <div className="fixed top-4 right-4">
        <ThemeToggle />
      </div>

      <div className="w-full max-w-md space-y-6">
        <div className="flex flex-col items-center text-center">
          <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl bg-accent/12 text-accent ring-1 ring-accent/25">
            <AudioLines className="h-6 w-6" />
          </div>
          <h1 className="text-xl font-semibold tracking-tight text-fg">
            Voice Gateway
          </h1>
          <p className="mt-1 text-sm text-fg-muted">
            {needsSetup
              ? "首次启动：设置管理员账号，随后即可粘贴厂商密钥启用语音服务"
              : "登录控制台管理语音厂商、插件、音色与 API Key"}
          </p>
        </div>

        <Card>
          <CardContent className="pt-6">
            <form onSubmit={submit} className="space-y-4">
              {error && <AlertBanner tone="danger">{error}</AlertBanner>}

              <FormField label="管理员用户名" htmlFor="vg-user" required>
                <Input
                  id="vg-user"
                  autoComplete="username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder="admin"
                />
              </FormField>

              <FormField
                label="密码"
                htmlFor="vg-pass"
                required
                hint={needsSetup ? "使用 Argon2id 加密保存，长度至少 12 位字符" : undefined}
              >
                <Input
                  id="vg-pass"
                  type="password"
                  autoComplete={needsSetup ? "new-password" : "current-password"}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={needsSetup ? "至少 12 位安全密码" : "输入管理员密码"}
                />
              </FormField>

              {needsSetup && (
                <FormField label="确认密码" htmlFor="vg-confirm" required>
                  <Input
                    id="vg-confirm"
                    type="password"
                    autoComplete="new-password"
                    value={confirm}
                    onChange={(e) => setConfirm(e.target.value)}
                    placeholder="再次输入密码"
                  />
                </FormField>
              )}

              <Button
                type="submit"
                variant="primary"
                className="w-full"
                loading={busy}
              >
                <ShieldCheck className="h-4 w-4" />
                {needsSetup ? "创建管理员并进入控制台" : "登录控制台"}
              </Button>
            </form>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
