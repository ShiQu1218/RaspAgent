import { useEffect, useState } from "react";
import { api } from "../../api/client";
import { fill, useI18n } from "../../i18n";
import { Alert, Button, ListGroup, ListRow } from "../../ui/primitives";
import { SettingsHeader } from "./SettingsHeader";

interface PushConfig {
  enabled: boolean;
  publicKey: string;
  subscribedCount: number;
}

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = "=".repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(base64);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

function toB64Url(buf: ArrayBuffer | null): string {
  if (!buf) return "";
  const bytes = new Uint8Array(buf);
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function Notifications() {
  const { t } = useI18n();
  const [config, setConfig] = useState<PushConfig | null>(null);
  const [localSub, setLocalSub] = useState<PushSubscription | null>(null);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const supported = typeof window !== "undefined" && "serviceWorker" in navigator && "PushManager" in window;

  useEffect(() => {
    let current = true;
    api<PushConfig>("/push/config").then(
      (value) => {
        if (current) setConfig(value);
      },
      () => {
        if (current) setError(t.error.unreachable);
      },
    );
    if (supported) {
      navigator.serviceWorker
        .getRegistration("/sw.js")
        .then((reg) => reg?.pushManager.getSubscription() ?? null)
        .then((sub) => {
          if (current) setLocalSub(sub);
        })
        .catch(() => {});
    }
    return () => {
      current = false;
    };
  }, [supported, t.error.unreachable]);

  const toggleEnabled = async (enabled: boolean) => {
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      setConfig(await api<PushConfig>("/push/config", { method: "PUT", body: { enabled } }));
    } catch {
      setError(t.error.unreachable);
    } finally {
      setBusy(false);
    }
  };

  const subscribe = async () => {
    if (!config || !supported) return;
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      const perm = await Notification.requestPermission();
      if (perm !== "granted") {
        setError(t.notifications.denied);
        return;
      }
      const reg = await navigator.serviceWorker.register("/sw.js");
      await navigator.serviceWorker.ready;
      const sub = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: urlBase64ToUint8Array(config.publicKey) as unknown as BufferSource,
      });
      const updated = await api<PushConfig>("/push/subscriptions", {
        method: "POST",
        body: {
          endpoint: sub.endpoint,
          p256dh: toB64Url(sub.getKey("p256dh")),
          auth: toB64Url(sub.getKey("auth")),
        },
      });
      setLocalSub(sub);
      setConfig(updated);
      setStatus(t.notifications.subscribed);
    } catch {
      setError(t.notifications.subscribeFailed);
    } finally {
      setBusy(false);
    }
  };

  const unsubscribe = async () => {
    if (!localSub) return;
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      const endpoint = localSub.endpoint;
      await localSub.unsubscribe().catch(() => {});
      const updated = await api<PushConfig>("/push/subscriptions", { method: "DELETE", body: { endpoint } });
      setLocalSub(null);
      setConfig(updated);
      setStatus(t.notifications.unsubscribed);
    } catch {
      setError(t.error.unreachable);
    } finally {
      setBusy(false);
    }
  };

  const sendTest = async () => {
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      await api("/push/test", { method: "POST" });
      setStatus(t.notifications.testSent);
    } catch {
      setError(t.error.unreachable);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <SettingsHeader title={t.settings.sections.notifications} />
      <div className="page settings-page">
        <ListGroup>
          <ListRow
            label={
              <label className="capture-switch">
                <input
                  type="checkbox"
                  role="switch"
                  checked={config?.enabled ?? false}
                  disabled={!config || busy}
                  onChange={(event) => void toggleEnabled(event.target.checked)}
                />
                {t.notifications.label}
              </label>
            }
          />
        </ListGroup>
        <p className="meta">{t.notifications.privacy}</p>
        <p className="meta">{t.notifications.iosHint}</p>
        {config && <p role="status">{fill(t.notifications.devices, { count: String(config.subscribedCount) })}</p>}
        {!supported && <Alert>{t.notifications.unsupported}</Alert>}
        {supported && (
          <div className="capture-actions">
            {localSub ? (
              <Button disabled={busy} onClick={() => void unsubscribe()}>
                {t.notifications.unsubscribe}
              </Button>
            ) : (
              <Button variant="primary" disabled={!config || busy} onClick={() => void subscribe()}>
                {t.notifications.subscribe}
              </Button>
            )}
            <Button disabled={!config?.enabled || !config.subscribedCount || busy} onClick={() => void sendTest()}>
              {t.notifications.test}
            </Button>
          </div>
        )}
        {status && <Alert>{status}</Alert>}
        {error && <Alert tone="danger">{error}</Alert>}
      </div>
    </>
  );
}
