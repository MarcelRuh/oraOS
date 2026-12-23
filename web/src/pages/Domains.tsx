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
  TextArea,
  TextField,
} from "../components/ui";
import { useApi } from "../lib/useApi";
import { usePrefs } from "../lib/prefs";

type Mode = S["CertificateMode"];
type Status = S["GatewayView"];
type Route = Status["routes"][number];

export function Domains() {
  const { t, lang } = usePrefs();
  const { data, error, loading, reload } = useApi<Status>("/system/domains");
  const [dialog, setDialog] = useState<{
    route?: Route;
    remove: boolean;
  } | null>(null);
  const [mode, setMode] = useState<Mode>("local");
  const [target, setTarget] = useState("");
  const selected = data?.targets.find((a) => `${a.id}:${a.port}` === target);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const lock = useRef(false);
  const id = useId();
  const modes = {
    local: t("Selbstsigniert", "Self-signed"),
    import: t("Eigenes Zertifikat", "Custom certificate"),
    acme: "Let's Encrypt",
  };
  const route = dialog?.route;
  const label = (app: string) =>
    app
      ? (data?.targets.find((a) => a.id === app)?.name ?? app)
      : t("oraOS-Verwaltung", "oraOS administration");
  function open(route?: Route, remove = false) {
    setFailure("");
    setTarget(
      route ? (route.app ? `${route.app}:${route.appPort}` : "@admin") : "",
    );
    setMode(route?.mode ?? "local");
    setDialog({ route, remove });
  }

  async function submit(form?: FormData) {
    if (lock.current || !data) return;
    lock.current = true;
    setBusy(true);
    setFailure("");
    try {
      const input = form
        ? {
            host: form.get("host"),
            mode,
            app: selected?.id ?? "",
            appPort: selected?.port,
            port: Number(form.get("port")),
            cert: form.get("cert") ?? "",
            key: form.get("key") ?? "",
            accept: form.has("accept"),
            allowAdmin: target === "@admin" && form.has("allowAdmin"),
            replace: !!route,
          }
        : { host: route?.host };
      await api.post("/system/domains", {
        action: form ? "save" : "remove",
        input,
      });
      setDialog(null);
      await reload();
    } catch (e) {
      setFailure(errorText(e));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }

  return (
    <Card
      title={t("Domains & Zertifikate", "Domains & certificates")}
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
            "Der Reverse Proxy leitet jede Domain über einen separaten HTTPS-Port an genau ein Ziel weiter. Deine bisherige oraOS-Adresse bleibt erhalten.",
            "The reverse proxy routes each domain to one destination over a separate HTTPS port. Your existing oraOS address stays active.",
          )}
        </p>
        <ErrorText error={error} />
        {loading && <Loading />}
        {data && (
          <>
            {data.routes.length > 0 && !data.running && (
              <Alert tone="warn">
                {t(
                  "Der Proxy ist offline. Prüfe den Port und speichere eine Domain erneut.",
                  "Proxy offline. Check the port and save a domain again.",
                )}
              </Alert>
            )}
            {data.routes.map((item) => (
              <div
                key={item.host}
                className="space-y-2 border-t border-stone-500/20 pt-4 text-sm"
              >
                <strong className="break-all">
                  {item.host}:{data.port}
                </strong>
                <p className="break-words">
                  {label(item.app)}
                  {item.appPort && ` · TCP ${item.appPort}`} ·{" "}
                  {modes[item.mode]}
                </p>
                {!item.available && (
                  <Alert tone="warn">
                    {t(
                      "Die Ziel-App ist nicht verfügbar.",
                      "The target app is unavailable.",
                    )}
                  </Alert>
                )}
                {item.expires ? (
                  <p>
                    {t("Gültig bis", "Valid until")}{" "}
                    {new Date(item.expires).toLocaleDateString(lang)}
                  </p>
                ) : (
                  <p>
                    {item.mode === "acme"
                      ? t(
                          "Zertifikat beim ersten HTTPS-Aufruf anfordern. Danach aktualisieren.",
                          "The first HTTPS request triggers issuance. Refresh afterwards.",
                        )
                      : t(
                          "Zertifikat prüfen und ersetzen.",
                          "Check and replace the certificate.",
                        )}
                  </p>
                )}
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" disabled={busy} onClick={() => open(item)}>
                    {t("Bearbeiten", "Edit")}
                  </Button>
                  <Button
                    size="sm"
                    disabled={busy}
                    onClick={() => open(item, true)}
                  >
                    {t("Entfernen …", "Remove …")}
                  </Button>
                </div>
              </div>
            ))}
            <Button
              icon="plus"
              variant="primary"
              disabled={busy}
              onClick={() => open()}
            >
              {t("Domain hinzufügen", "Add domain")}
            </Button>
          </>
        )}
      </div>
      {dialog && data && (
        <Modal
          open
          onClose={() => setDialog(null)}
          closeDisabled={busy}
          title={
            dialog.remove
              ? t("Domain entfernen", "Remove domain")
              : route
                ? t("Domain bearbeiten", "Edit domain")
                : t("Domain hinzufügen", "Add domain")
          }
        >
          {dialog.remove ? (
            <div className="space-y-4">
              <p className="break-all">
                {route?.host} · {label(route?.app ?? "")}
                {route?.appPort && ` · TCP ${route.appPort}`}
              </p>
              <p>
                {t(
                  "Neue Anfragen über diese Domain werden abgelehnt. DNS-Einträge bleiben bestehen.",
                  "New requests for this domain will be rejected. DNS records are kept.",
                )}
              </p>
              <ErrorText error={failure} />
              <Button
                variant="danger"
                busy={busy}
                onClick={() => void submit()}
              >
                {t("Domain entfernen", "Remove domain")}
              </Button>
            </div>
          ) : (
            <form
              className="space-y-4"
              onSubmit={(event) => {
                event.preventDefault();
                void submit(new FormData(event.currentTarget));
              }}
            >
              <TextField
                name="host"
                label="Domain"
                autoCapitalize="none"
                placeholder="nas.example.org"
                data-autofocus
                required
                defaultValue={route?.host}
                readOnly={!!route}
                hint={t(
                  "Lege beim DNS-Anbieter einen Eintrag für diese Adresse an.",
                  "Create this record at your DNS provider.",
                )}
              />
              <Field label={t("Ziel", "Destination")} htmlFor={id}>
                <Select
                  id={id}
                  required
                  value={target}
                  onChange={(event) => setTarget(event.target.value)}
                >
                  <option value="">
                    {t("Ziel auswählen", "Select a destination")}
                  </option>
                  {data.targets.map((a) => (
                    <option
                      key={`${a.id}:${a.port}`}
                      value={`${a.id}:${a.port}`}
                    >
                      {a.name} · TCP {a.port}
                    </option>
                  ))}
                  <option value="@admin">{label("")}</option>
                </Select>
              </Field>
              <TextField
                name="port"
                type="number"
                label={t("HTTPS-Port des Proxys", "Proxy HTTPS port")}
                min={1024}
                max={65535}
                defaultValue={data.port}
                required
                readOnly={data.running}
                hint={t(
                  "Alle Domains verwenden diesen Port. Verwende eine eigene Domain je Dienst.",
                  "All domains share this port. Use a separate domain per service.",
                )}
              />
              <Field
                label={t("Zertifikat", "Certificate")}
                htmlFor={id + "mode"}
              >
                <Select
                  id={id + "mode"}
                  value={mode}
                  onChange={(event) => setMode(event.target.value as Mode)}
                >
                  {Object.entries(modes).map(([key, text]) => (
                    <option key={key} value={key}>
                      {text}
                    </option>
                  ))}
                </Select>
              </Field>
              {mode === "local" && (
                <p className="text-sm">
                  {t(
                    "oraOS erstellt ein lokales Zertifikat. Der Browser zeigt eine Warnung.",
                    "oraOS generates a local certificate. Your browser will display a warning.",
                  )}
                </p>
              )}
              {mode === "import" && (
                <>
                  <Field
                    htmlFor={id + "cert"}
                    label={t(
                      "Zertifikatskette (PEM)",
                      "Certificate chain (PEM)",
                    )}
                  >
                    <TextArea
                      name="cert"
                      id={id + "cert"}
                      required
                      rows={3}
                      spellCheck={false}
                    />
                  </Field>
                  <Field
                    htmlFor={id + "key"}
                    label={t("Privater Schlüssel (PEM)", "Private key (PEM)")}
                  >
                    <TextArea
                      name="key"
                      id={id + "key"}
                      required
                      rows={3}
                      spellCheck={false}
                      autoComplete="off"
                    />
                  </Field>
                </>
              )}
              {mode === "acme" && (
                <>
                  <p className="text-sm">
                    {t(
                      "Leite am Router TCP 443 direkt zum HTTPS-Port des Proxys. Let's Encrypt prüft die Domain beim ersten Aufruf und erneuert das Zertifikat automatisch.",
                      "Forward TCP 443 directly to the proxy HTTPS port. Let's Encrypt validates the domain on first use and renews automatically.",
                    )}
                  </p>
                  <label className="flex min-h-11 items-center gap-3 text-sm">
                    <input type="checkbox" required name="accept" />
                    <span>
                      {t("Ich akzeptiere die ", "I accept the ")}
                      <a
                        className="underline"
                        href="https://letsencrypt.org/repository/"
                        target="_blank"
                        rel="noreferrer"
                      >
                        {t(
                          "Bedingungen von Let's Encrypt",
                          "Let's Encrypt terms",
                        )}
                      </a>
                      .
                    </span>
                  </label>
                </>
              )}
              {target && (
                <Alert tone="warn">
                  {target === "@admin"
                    ? t(
                        "Du gibst die oraOS-Anmeldung auf diesem Port frei. Eine Portweiterleitung macht sie im Internet erreichbar.",
                        "This exposes oraOS sign-in on this port. Port forwarding makes it publicly reachable.",
                      )
                    : t(
                        "Wähle den HTTP-Port der App. Prüfe ihren Zugangsschutz, da die oraOS-Anmeldung hier entfällt.",
                        "Choose the app’s HTTP port. Check its access controls as oraOS sign-in will not be required.",
                      )}
                </Alert>
              )}
              {target === "@admin" && (
                <label className="flex min-h-11 items-center gap-3 text-sm">
                  <input
                    type="checkbox"
                    name="allowAdmin"
                    required
                    className="size-5 shrink-0"
                  />
                  {t(
                    "Ich möchte die oraOS-Verwaltung über diese Domain erreichbar machen.",
                    "I want to expose oraOS administration on this domain.",
                  )}
                </label>
              )}
              <ErrorText error={failure} />
              <Button
                type="submit"
                variant="primary"
                busy={busy}
                disabled={!target || (target !== "@admin" && !selected)}
              >
                {route
                  ? t("Änderungen übernehmen", "Apply changes")
                  : t("Domain aktivieren", "Enable domain")}
              </Button>
            </form>
          )}
        </Modal>
      )}
    </Card>
  );
}
