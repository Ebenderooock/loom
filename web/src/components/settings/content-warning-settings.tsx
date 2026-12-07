import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useAuth } from "@/hooks/use-auth";
import { apiFetch } from "@/lib/fetch";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmActionButton } from "@/components/ui/confirm-action";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

interface WarningSettings {
  key_set: boolean;
  key_from_env: boolean;
}

const queryKey = ["content-warning-settings"];
const endpoint = "/api/v1/content-warning-settings";

async function requestSettings(
  body?: { api_key: string; clear_api_key: boolean },
  signal?: AbortSignal,
): Promise<WarningSettings> {
  const response = await apiFetch(endpoint, {
    method: body ? "PUT" : "GET",
    signal,
    ...(body && {
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  });
  if (!response.ok) {
    throw new Error(
      body
        ? "Could not update content warning settings. Please try again."
        : "Could not load content warning settings. Please try again.",
    );
  }
  const data: unknown = await response.json();
  if (
    !data ||
    typeof data !== "object" ||
    !("key_set" in data) ||
    typeof data.key_set !== "boolean" ||
    !("key_from_env" in data) ||
    typeof data.key_from_env !== "boolean"
  ) {
    throw new Error("Unexpected content warning settings response.");
  }
  return { key_set: data.key_set, key_from_env: data.key_from_env };
}

export function ContentWarningSettings() {
  const { user } = useAuth();
  const admin = user?.role === "admin";
  const queryClient = useQueryClient();
  const [apiKey, setApiKey] = useState("");
  const [notice, setNotice] = useState("");
  const trimmedKey = apiKey.trim();
  const invalidKey = trimmedKey !== "" && !/^[!-~]{1,256}$/.test(trimmedKey);
  const settings = useQuery({
    queryKey,
    queryFn: ({ signal }) => requestSettings(undefined, signal),
    enabled: admin,
  });
  const update = useMutation({
    mutationFn: (body: { api_key: string; clear_api_key: boolean }) =>
      requestSettings(body),
    onSuccess: async (data, body) => {
      await queryClient.cancelQueries({ queryKey });
      queryClient.setQueryData(queryKey, data);
      setApiKey("");
      setNotice(body.clear_api_key ? "Saved key cleared." : "API key saved.");
    },
  });

  if (!admin) return null;

  const status = settings.data;
  return (
    <Card>
      <CardHeader>
        <CardTitle>DoesTheDogDie content warnings</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        <p className="text-sm text-muted-foreground">
          Get an API key from your{" "}
          <a
            href="https://www.doesthedogdie.com/profile"
            target="_blank"
            rel="noopener noreferrer"
            className="text-primary underline"
          >
            DoesTheDogDie profile
          </a>{" "}
          and review the{" "}
          <a
            href="https://www.doesthedogdie.com/api/terms"
            target="_blank"
            rel="noopener noreferrer"
            className="text-primary underline"
          >
            API terms
          </a>{" "}
          before enabling content warnings.
        </p>
        {settings.isPending ? (
          <p role="status" className="text-sm">
            Loading content warning settings…
          </p>
        ) : settings.isError || !status ? (
          <div className="space-y-2">
            <p role="alert" className="text-sm text-destructive">
              Could not load content warning settings. Please try again.
            </p>
            <Button variant="outline" onClick={() => void settings.refetch()}>
              Retry
            </Button>
          </div>
        ) : (
          <>
            <p className="text-sm">
              Status:{" "}
              {status.key_set
                ? "Configured with a saved key."
                : status.key_from_env
                  ? "Configured using the server environment."
                  : "Not configured."}
            </p>
            <p className="text-sm text-muted-foreground">
              Saved keys take precedence over the server environment. Clearing a
              saved key reverts to the environment key if one is available.
              Existing keys cannot be displayed.
            </p>
            <form
              className="space-y-3"
              onSubmit={(event) => {
                event.preventDefault();
                if (!trimmedKey || invalidKey || update.isPending) return;
                setNotice("");
                update.mutate({ api_key: trimmedKey, clear_api_key: false });
              }}
            >
              <div className="space-y-2">
                <Label htmlFor="content-warning-api-key">
                  New or replacement API key
                </Label>
                <Input
                  id="content-warning-api-key"
                  type="password"
                  autoComplete="new-password"
                  value={apiKey}
                  disabled={update.isPending}
                  aria-invalid={invalidKey}
                  aria-describedby={
                    invalidKey ? "content-warning-api-key-error" : undefined
                  }
                  onChange={(event) => setApiKey(event.target.value)}
                />
                {invalidKey && (
                  <p
                    id="content-warning-api-key-error"
                    className="text-sm text-destructive"
                  >
                    Use printable characters without spaces, up to 256
                    characters.
                  </p>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <Button
                  type="submit"
                  disabled={!trimmedKey || invalidKey || update.isPending}
                >
                  {update.isPending ? "Updating…" : "Save API key"}
                </Button>
                {status.key_set && (
                  <ConfirmActionButton
                    actionLabel="Clear saved key"
                    title="Clear saved API key?"
                    description="Remove the saved DoesTheDogDie API key."
                    warning="Content warnings will use the server environment key if available; otherwise they will be disabled."
                    confirmLabel="Clear saved key"
                    disabled={update.isPending}
                    onConfirm={async () => {
                      setNotice("");
                      await update
                        .mutateAsync({
                          api_key: "",
                          clear_api_key: true,
                        })
                        .catch(() => undefined);
                    }}
                  />
                )}
              </div>
            </form>
            {update.isError && (
              <p role="alert" className="text-sm text-destructive">
                Could not update content warning settings. Please try again.
              </p>
            )}
            {notice && (
              <p role="status" className="text-sm">
                {notice}
              </p>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
