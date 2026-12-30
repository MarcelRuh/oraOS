import { useId, useRef, useState } from "react";
import { api, errorText, type S } from "../api/client";
import {
  Alert,
  Button,
  Card,
  ErrorText,
  Field,
  Loading,
  Modal,
  Select,
  TextField,
} from "../components/ui";
import { useApi } from "../lib/useApi";
import { usePrefs } from "../lib/prefs";
import { bytes } from "../lib/format";

type Kind = S["ExternalKind"];
type View = S["ExternalStorageView"];
type Entry = View["entries"][number];
const kinds = {
  usb: "USB",
  smb: "SMB 3",
  nfs: "NFS 4",
  webdav: "WebDAV (HTTPS)",
};
const examples = {
  smb: "//nas/Daten",
  nfs: "nas:/export/daten",
  webdav: "https://cloud.example.org/remote.php/dav/files/alex/",
};

export function ExternalStorage() {
  const { t, lang } = usePrefs();
  const { data, error, loading, reload } = useApi<View>("/storage/external");
  const [dialog, setDialog] = useState<"new" | Entry | null>(null);
  const [kind, setKind] = useState<Kind>("usb");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const locked = useRef(false);
  const id = useId();
  const auth = kind === "smb" || kind === "webdav";
  const edit = (value: typeof dialog) => {
    if (locked.current) return;
    setDialog(value);
    setFailure("");
    setKind(data?.usb.length ? "usb" : "smb");
  };

  async function change(
    action: "connect" | "remove" | "retry" | "eject",
    entry?: Entry,
    form?: FormData,
  ) {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    setFailure("");
    try {
      await api.post("/storage/external", {
        action,
        id: entry?.id,
        input: form ? Object.fromEntries(form) : undefined,
      });
      setDialog(null);
    } catch (e) {
      setFailure(errorText(e));
    } finally {
      // Offene „Dateien“ zeigen das Laufwerk sofort an oder nehmen es weg.
      document.dispatchEvent(new Event("oraos:drives-changed"));
      await reload();
      locked.current = false;
      setBusy(false);
    }
  }

  return (
    <Card
      title={t("Externe Speicher", "External storage")}
      actions={
        <Button
          size="sm"
          onClick={() => void reload()}
          disabled={busy || loading}
        >
          {t("Aktualisieren", "Refresh")}
        </Button>
      }
    >
      <div className="space-y-4">
        <p className="text-sm text-stone-600 dark:text-stone-300">
          {t(
            "Verbinde einen Speicher für Sicherungen. Für die Dateisynchronisation kannst du USB-Platten sowie SMB- und NFS-Freigaben nutzen. Wähle vor dem Abziehen „Auswerfen“ und warte, bis die Platte offline ist. Die Verbindung bleibt gespeichert.",
            "Connect storage for backups. You can use USB drives, SMB and NFS shares for file sync. Before unplugging a drive, choose Eject and wait until it is offline. The connection is saved.",
          )}
        </p>
        {loading && <Loading />}
        <ErrorText error={error || (!dialog ? failure : "")} />
        {data?.disabled && (
          <Alert>
            {t(
              "Im Testmodus sind Laufwerke deaktiviert.",
              "Mounts are disabled in development mode.",
            )}
          </Alert>
        )}
        {data && !data.disabled && (
          <>
            {data.scanFailed && (
              <Alert tone="warn">
                {t(
                  "USB-Laufwerke konnten nicht geprüft werden.",
                  "Could not check USB drives.",
                )}
              </Alert>
            )}
            {data.entries.length === 0 && (
              <p className="text-sm">
                {t(
                  "Noch kein Speicher verbunden.",
                  "No storage connected yet.",
                )}
              </p>
            )}
            {data.entries.map((entry) => (
              <div
                key={entry.id}
                className="flex flex-wrap items-center justify-between gap-3 border-t border-stone-500/20 pt-4"
              >
                <div className="min-w-0 space-y-1 break-all text-sm">
                  <strong>{entry.name}</strong> · {kinds[entry.kind]} ·{" "}
                  {entry.online
                    ? t("Verbunden", "Connected")
                    : t("Offline", "Offline")}
                  {entry.kind !== "usb" && <p>{entry.source}</p>}
                  <code className="text-xs">{entry.path}</code>
                </div>
                <div className="flex flex-wrap gap-2">
                  {entry.kind === "usb" && entry.online && (
                    <Button
                      size="sm"
                      disabled={busy}
                      onClick={() => void change("eject", entry)}
                    >
                      {t("Auswerfen", "Eject")}
                    </Button>
                  )}
                  {!entry.online && (
                    <Button
                      size="sm"
                      disabled={busy}
                      onClick={() => void change("retry", entry)}
                    >
                      {t("Erneut verbinden", "Reconnect")}
                    </Button>
                  )}
                  <Button size="sm" disabled={busy} onClick={() => edit(entry)}>
                    {t("Entfernen …", "Remove …")}
                  </Button>
                </div>
              </div>
            ))}
            <Button
              variant="primary"
              icon="plus"
              disabled={busy}
              onClick={() => edit("new")}
            >
              {t("Speicher verbinden", "Connect storage")}
            </Button>
          </>
        )}
      </div>
      {dialog && (
        <Modal
          open
          onClose={() => edit(null)}
          closeDisabled={busy}
          title={
            dialog === "new"
              ? t("Speicher verbinden", "Connect storage")
              : t("Verbindung entfernen", "Remove connection")
          }
        >
          {dialog === "new" ? (
            <form
              className="space-y-4"
              onSubmit={(event) => {
                event.preventDefault();
                void change(
                  "connect",
                  undefined,
                  new FormData(event.currentTarget),
                );
              }}
            >
              <Field label={t("Anschluss", "Connection")} htmlFor={id}>
                <Select
                  id={id}
                  name="kind"
                  data-autofocus
                  value={kind}
                  onChange={(event) => {
                    setKind(event.target.value as Kind);
                    setFailure("");
                  }}
                >
                  {Object.entries(kinds).map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
                </Select>
              </Field>
              <TextField
                name="name"
                required
                maxLength={31}
                pattern="[a-z][a-z0-9_\-]*"
                placeholder="backup"
                label="Name"
                hint={t(
                  "Mit einem Kleinbuchstaben beginnen. Ziffern, Bindestrich und Unterstrich sind erlaubt.",
                  "Start with a lowercase letter. Digits, hyphens and underscores are allowed.",
                )}
              />
              {kind === "usb" ? (
                <Field
                  htmlFor={id + "usb"}
                  label={t("USB-Laufwerk", "USB drive")}
                  hint={t(
                    "Nur freie USB-Laufwerke mit vorhandenem Dateisystem. Es wird nichts formatiert.",
                    "Only unused USB drives with a supported file system. No formatting.",
                  )}
                >
                  <Select
                    id={id + "usb"}
                    name="source"
                    required
                    defaultValue=""
                  >
                    <option value="">
                      {data?.usb.length
                        ? t("Laufwerk wählen", "Select a drive")
                        : t("Kein passendes Laufwerk", "No suitable drive")}
                    </option>
                    {data?.usb.map((v) => (
                      <option key={v.id} value={v.id}>
                        {v.label} · {bytes(v.bytes, lang)} · {v.fs}
                      </option>
                    ))}
                  </Select>
                </Field>
              ) : (
                <TextField
                  key={kind}
                  name="source"
                  label={t("Adresse", "Address")}
                  required
                  placeholder={examples[kind]}
                  autoCapitalize="none"
                />
              )}
              {auth && (
                <>
                  <TextField
                    name="user"
                    label={t("Benutzername", "Username")}
                    required
                    autoComplete="off"
                  />
                  <TextField
                    name="password"
                    label={t("Passwort", "Password")}
                    type="password"
                    autoComplete="new-password"
                    required
                    hint={t(
                      "Die Zugangsdaten bleiben in einer nur für root lesbaren Datei auf diesem Gerät.",
                      "Credentials are stored in a root-only file on this device.",
                    )}
                  />
                </>
              )}
              {kind === "webdav" && (
                <Alert tone="warn">
                  {t(
                    "Plane für WebDAV auf der lokalen Platte Platz für das komprimierte Archiv plus 1 GiB Reserve ein.",
                    "Allow space on the local disk for the compressed archive plus 1 GiB of free space when using WebDAV.",
                  )}
                </Alert>
              )}
              <ErrorText error={failure} />
              <Button
                type="submit"
                variant="primary"
                busy={busy}
                disabled={kind === "usb" && !data?.usb.length}
              >
                {t("Verbinden", "Connect")}
              </Button>
            </form>
          ) : (
            <div className="space-y-4">
              <p className="break-words">
                {dialog.name} ·{" "}
                {t(
                  "oraOS trennt die Verbindung und vergisst die Zugangsdaten. Die Dateien bleiben erhalten. Sicherungspläne mit diesem Ziel können dann nicht mehr laufen.",
                  "oraOS disconnects the storage and forgets its credentials. Files are kept. Scheduled backups to this destination will stop working.",
                )}
              </p>
              <ErrorText error={failure} />
              <Button
                variant="danger"
                busy={busy}
                onClick={() => void change("remove", dialog)}
              >
                {t("Verbindung entfernen", "Remove connection")}
              </Button>
            </div>
          )}
        </Modal>
      )}
    </Card>
  );
}
