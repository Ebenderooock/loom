import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@/components/ui/sheet";
import { useLibraries } from "@/lib/libraries-api";
import { useMediaPreferences } from "@/lib/media-info-api";
import {
  loadTitle,
  searchTitles,
  titleJSON,
  titleKey,
  type TitleDefaults,
  type TitleDetails,
  type TitleIdentity,
  type TitleMedia,
} from "@/lib/title-api";
import {
  ArtistMetadata,
  TitleCredits,
  TitleRating,
  TitleSynopsis,
  titleImage,
} from "./title-metadata";
import { ExternalAlbumDetails } from "./album-metadata";
import {
  LibraryMediaSheet,
  type LibraryMediaTarget,
} from "@/components/library-media-sheet";

type Profile = { id: string; name: string };
type Membership = Record<string, string>;

function qualitySessionKey(media: TitleMedia) {
  return `loom:add-quality:${media === "artist" ? "audio" : "video"}`;
}

function readSessionQuality(media: TitleMedia) {
  try {
    return sessionStorage.getItem(qualitySessionKey(media)) ?? undefined;
  } catch (error) {
    console.warn("Unable to read session quality preference", error);
    return undefined;
  }
}

function rememberSessionQuality(media: TitleMedia, profileId: string) {
  try {
    sessionStorage.setItem(qualitySessionKey(media), profileId);
  } catch (error) {
    console.warn("Unable to save session quality preference", error);
  }
}

async function createLibraryTitle(
  identity: TitleIdentity,
  details: TitleDetails,
  settings: {
    libraryId: string;
    profileId: string;
    metadataId: string;
    monitoring: string;
    seasonFolder: boolean;
    seriesType: string;
    search: boolean;
  },
) {
  const title = details.title;
  const providerId = identity.media === "artist" ? title.mbid : title.tmdb_id;
  if (!providerId)
    throw new Error("The provider did not return a valid title identity.");
  const {
    libraryId,
    profileId,
    metadataId,
    monitoring,
    seasonFolder,
    seriesType,
    search,
  } = settings;
  const payload =
    identity.media === "movie"
      ? {
          ...title,
          title: title.title || identity.title,
          tmdb_id: providerId,
          metadata_provider: "tmdb",
          quality_profile_id: profileId,
          library_id: libraryId,
          monitoring_status:
            monitoring === "none" ? "unmonitored" : "monitored",
          search,
        }
      : identity.media === "series"
        ? {
            tmdbId: providerId,
            qualityProfileId: profileId,
            libraryId,
            monitoringStatus: monitoring,
            seasonFolder,
            seriesType,
            search,
          }
        : {
            mbid: providerId,
            qualityProfileId: profileId,
            libraryId,
            metadataProfileId: metadataId || undefined,
            monitoringStatus:
              monitoring === "none" ? "unmonitored" : "monitored",
            search,
          };
  return titleJSON<{ id?: string; data?: { id?: string } }>(
    `/api/v1/${identity.media === "movie" ? "movies" : identity.media === "series" ? "series" : "artists"}`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    },
  );
}

// These controlled dialogs are opened by page cards, not DialogTrigger. Keep
// the actual opener so closing restores keyboard focus rather than the body.
export function useTitleDialogFocus() {
  const opener = useRef<HTMLElement | null>(null);
  return {
    onOpenAutoFocus: (event: Event) => {
      opener.current =
        document.activeElement instanceof HTMLElement
          ? document.activeElement
          : null;
      event.preventDefault();
      if (event.target instanceof HTMLElement) {
        event.target.focus({ preventScroll: true });
      }
    },
    onCloseAutoFocus: (event: Event) => {
      event.preventDefault();
      if (opener.current?.isConnected)
        opener.current.focus({ preventScroll: true });
    },
  };
}

async function loadMembership(
  media: TitleMedia,
  signal?: AbortSignal,
): Promise<Membership> {
  const found: Membership = {};
  let offset = 0;
  for (;;) {
    const url =
      media === "movie"
        ? `/api/v1/movies?limit=1000&offset=${offset}`
        : `/api/v1/${media === "artist" ? "artists" : "series"}`;
    const body = await titleJSON<
      | Array<{ id: string; tmdbId?: string; mbid?: string }>
      | { data: Array<{ id: string; tmdbId?: string; mbid?: string }> }
    >(url, { signal });
    const rows = Array.isArray(body) ? body : (body.data ?? []);
    for (const row of rows) {
      const id = media === "artist" ? row.mbid : row.tmdbId;
      if (id) found[id] = row.id;
    }
    if (media !== "movie" || rows.length < 1000) return found;
    offset += rows.length;
  }
}

function useMembership(media: TitleMedia, enabled = true) {
  return useQuery({
    queryKey: ["title-membership", media],
    queryFn: ({ signal }) => loadMembership(media, signal),
    enabled,
    staleTime: 0,
  });
}

function SelectField({
  label,
  value,
  onChange,
  options,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: Profile[];
}) {
  const id = useId();
  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-11 w-full min-w-0 rounded-md border border-input bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {!value && <option value="">Select {label.toLowerCase()}</option>}
        {options.map((option) => (
          <option key={option.id} value={option.id}>
            {option.name}
          </option>
        ))}
      </select>
    </div>
  );
}

function Toggle({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <label className="flex min-h-11 cursor-pointer items-center gap-2 text-sm">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
        className="h-4 w-4 accent-accent"
      />
      {label}
    </label>
  );
}

export interface TitleContentProps {
  identity: TitleIdentity;
  initialView?: "details" | "add";
  defaults?: TitleDefaults;
  sourceItemId?: string;
  sourceName?: string;
  onAdded?: () => void;
  onPendingChange?: (pending: boolean) => void;
  onManage?: (target: LibraryMediaTarget) => void;
  onBack?: () => void;
  // Requests deliberately supply an action rather than getting library add
  // controls. Viewing metadata must never turn a request into a direct add.
  requestAction?: ReactNode;
}

function AddTitleSettings({
  identity,
  details,
  defaults,
  sourceItemId,
  sourceName,
  onAdded,
  batchTitles,
  onBatchTitleAdded,
  onPendingChange,
}: TitleContentProps & {
  details?: TitleDetails;
  batchTitles?: TitleIdentity[];
  onBatchTitleAdded?: (title: TitleIdentity) => void;
}) {
  const qc = useQueryClient();
  const librariesQuery = useLibraries();
  const { data: allLibraries = [], isLoading: librariesLoading } =
    librariesQuery;
  const mediaType = identity.media === "artist" ? "music" : identity.media;
  const libraries = allLibraries.filter(
    (library) => library.media_type === mediaType,
  );
  const preferencesQuery = useMediaPreferences();
  const { data: preferences } = preferencesQuery;
  const profiles = useQuery({
    queryKey: ["title-profiles", mediaType],
    queryFn: async ({ signal }) => {
      const body = await titleJSON<Profile[] | { data: Profile[] }>(
        mediaType === "music"
          ? "/api/v1/music/audio-quality-profiles"
          : "/api/v1/quality-profiles",
        { signal },
      );
      return Array.isArray(body) ? body : (body.data ?? []);
    },
  });
  const metadataProfiles = useQuery({
    queryKey: ["title-metadata-profiles"],
    queryFn: ({ signal }) =>
      titleJSON<Profile[]>("/api/v1/music/metadata-profiles", { signal }),
    enabled: mediaType === "music",
  });
  const membership = useMembership(identity.media);
  const [libraryChoice, setLibrary] = useState<string>();
  const [profileChoice, setProfile] = useState<string>();
  const profileChosen = useRef(false);
  const [sessionProfile] = useState(() => readSessionQuality(identity.media));
  const [metadataChoice, setMetadata] = useState<string>();
  const [monitorChoice, setMonitor] = useState<string>();
  const [search, setSearch] = useState(defaults?.search_on_add ?? true);
  const [seasonFolder, setSeasonFolder] = useState(true);
  const [seriesType, setSeriesType] = useState("auto");
  const [pending, setPending] = useState(false);
  const [persisted, setPersisted] = useState(false);
  const [completed, setCompleted] = useState(false);
  const [error, setError] = useState("");
  const lock = useRef(false);
  const libraryId =
    libraryChoice ??
    libraries.find((l) => l.path === defaults?.library_path)?.id ??
    libraries[0]?.id ??
    "";
  const library = libraries.find((l) => l.id === libraryId);
  const qualityProfiles = profiles.data ?? [];
  const preferred = [
    profileChoice,
    defaults?.quality_profile_id,
    sessionProfile,
    library?.quality_profile_id,
    preferences?.default_quality_profile_id,
  ].find((id) => qualityProfiles.some((profile) => profile.id === id));
  const profileId = preferred ?? qualityProfiles[0]?.id ?? "";
  const metadataId = metadataChoice ?? metadataProfiles.data?.[0]?.id ?? "";
  const monitoring =
    monitorChoice ??
    defaults?.monitor_type ??
    (library?.monitor_on_add === false ? "none" : "all");
  const providerId = batchTitles
    ? identity.id
    : identity.media === "artist"
      ? details?.title.mbid
      : details?.title.tmdb_id;
  const inLibrary =
    !batchTitles &&
    (identity.inLibrary || !!membership.data?.[providerId ?? ""]);

  const trackSource = async () => {
    if (sourceItemId)
      await titleJSON("/api/v1/import-lists/discover/track", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ item_id: sourceItemId }),
      });
  };
  const finish = async () => {
    await trackSource();
    await Promise.all([
      qc.invalidateQueries({ queryKey: ["title-membership", identity.media] }),
      qc.invalidateQueries({ queryKey: ["import-lists"] }),
      qc.invalidateQueries({ queryKey: ["music"] }),
    ]);
    setCompleted(true);
    onAdded?.();
  };
  const submit = async () => {
    if (lock.current) return;
    lock.current = true;
    setPending(true);
    onPendingChange?.(true);
    setError("");
    try {
      const settings = {
        libraryId,
        profileId,
        metadataId,
        monitoring,
        seasonFolder,
        seriesType,
        search,
      };
      if (batchTitles) {
        const failures: string[] = [];
        const successful: TitleIdentity[] = [];
        for (const item of batchTitles) {
          try {
            const fullDetails = await qc.fetchQuery({
              queryKey: titleKey(item),
              queryFn: ({ signal }) => loadTitle(item, signal),
              staleTime: 5 * 60_000,
            });
            const id =
              item.media === "artist"
                ? fullDetails.title.mbid
                : fullDetails.title.tmdb_id;
            if (!id)
              throw new Error(
                "The provider did not return a valid title identity.",
              );
            const latest = await membership.refetch();
            if (latest.error) throw latest.error;
            if (!latest.data?.[id] && !item.inLibrary) {
              await createLibraryTitle(item, fullDetails, settings);
              rememberSessionQuality(item.media, profileId);
            }
            successful.push(item);
          } catch (error) {
            failures.push(
              `${item.title}: ${error instanceof Error ? error.message : "Unable to add title"}`,
            );
          }
        }
        await qc.invalidateQueries({
          queryKey: ["title-membership", identity.media],
        });
        successful.forEach((item) => onBatchTitleAdded?.(item));
        if (successful.length) onAdded?.();
        if (failures.length) setError(failures.join("\n"));
        return;
      }
      if (!persisted) {
        // Recheck identity immediately before writing, including titles added in
        // another entry point while this form was open.
        const latest = await membership.refetch();
        if (latest.error) throw latest.error;
        if (!providerId)
          throw new Error(
            "The provider did not return a valid title identity.",
          );
        if (!latest.data?.[providerId] && !identity.inLibrary) {
          if (!details) throw new Error("Title details are not loaded.");
          const created = await createLibraryTitle(identity, details, settings);
          rememberSessionQuality(identity.media, profileId);
          const mediaID = created.id ?? created.data?.id;
          if (mediaID) {
            qc.setQueryData<Membership>(
              ["title-membership", identity.media],
              (old) => ({ ...old, [providerId]: mediaID }),
            );
          }
        }
        setPersisted(true);
      }
      await finish();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Unable to add title");
    } finally {
      lock.current = false;
      setPending(false);
      onPendingChange?.(false);
    }
  };
  const dataError =
    librariesQuery.error ||
    profiles.error ||
    membership.error ||
    (mediaType === "music" ? metadataProfiles.error : preferencesQuery.error);
  const disabled =
    pending ||
    librariesLoading ||
    profiles.isPending ||
    membership.isPending ||
    !!dataError ||
    !library ||
    !profileId ||
    !providerId ||
    (mediaType === "music"
      ? metadataProfiles.isPending
      : preferencesQuery.isPending);

  return (
    <div
      className="min-w-0 space-y-3 rounded-lg border bg-muted/20 p-3 sm:p-4"
      aria-label="Add settings"
    >
      {sourceName && (
        <p className="text-sm text-muted-foreground">
          Settings from {sourceName}. You can change them before adding.
        </p>
      )}
      {inLibrary && !persisted ? (
        <p role="status" className="text-sm">
          Already in your library.
        </p>
      ) : null}
      {!persisted && (
        <fieldset
          disabled={pending || !!inLibrary}
          className="min-w-0 space-y-2"
        >
          <div className="grid min-w-0 grid-cols-1 gap-4 sm:grid-cols-2">
            <SelectField
              label="Library"
              value={libraryId}
              options={libraries}
              onChange={(id) => {
                setLibrary(id);
                if (
                  !profileChosen.current &&
                  !qualityProfiles.some(
                    (profile) => profile.id === sessionProfile,
                  )
                )
                  setProfile(
                    libraries.find((l) => l.id === id)?.quality_profile_id ||
                      preferences?.default_quality_profile_id ||
                      qualityProfiles[0]?.id,
                  );
              }}
            />
            <SelectField
              label="Quality profile"
              value={profileId}
              options={qualityProfiles}
              onChange={(id) => {
                profileChosen.current = true;
                setProfile(id);
              }}
            />
            {mediaType === "music" && (
              <SelectField
                label="Metadata profile"
                value={metadataId}
                options={metadataProfiles.data ?? []}
                onChange={setMetadata}
              />
            )}
            {identity.media === "series" && (
              <>
                <SelectField
                  label="Series type"
                  value={seriesType}
                  onChange={setSeriesType}
                  options={[
                    { id: "auto", name: "auto-detect" },
                    ...["standard", "daily", "anime"].map((id) => ({
                      id,
                      name: id,
                    })),
                  ]}
                />
                <SelectField
                  label="Monitor"
                  value={monitoring}
                  onChange={setMonitor}
                  options={[
                    { id: "all", name: "All episodes" },
                    { id: "future", name: "Future episodes" },
                    { id: "missing", name: "Missing episodes" },
                    { id: "existing", name: "Existing episodes" },
                    { id: "pilot", name: "Pilot only" },
                    { id: "firstSeason", name: "First season" },
                    { id: "lastSeason", name: "Latest season" },
                    { id: "none", name: "None" },
                  ]}
                />
              </>
            )}
          </div>
          <div className="flex flex-wrap gap-x-4">
            {identity.media !== "series" && (
              <Toggle
                label="Monitor for downloads"
                checked={monitoring !== "none"}
                onChange={(value) => setMonitor(value ? "all" : "none")}
              />
            )}
            {identity.media === "series" && (
              <Toggle
                label="Season folders"
                checked={seasonFolder}
                onChange={setSeasonFolder}
              />
            )}
            <Toggle
              label={
                identity.media === "artist"
                  ? "Search for albums after adding"
                  : "Search after adding"
              }
              checked={search}
              onChange={setSearch}
            />
          </div>
        </fieldset>
      )}
      {!librariesLoading && !libraries.length && (
        <p
          role="alert"
          className="whitespace-pre-line text-sm text-destructive"
        >
          Configure a {mediaType} library in Settings → Libraries before adding.
        </p>
      )}
      {!profiles.isPending && !qualityProfiles.length && (
        <p role="alert" className="text-sm text-destructive">
          Configure a quality profile before adding.
        </p>
      )}
      {!!dataError && (
        <div role="alert">
          <p className="text-sm text-destructive">
            Unable to load add settings.
          </p>
          <Button
            className="min-h-11 w-full sm:w-auto"
            variant="outline"
            onClick={() => {
              void librariesQuery.refetch();
              void profiles.refetch();
              void membership.refetch();
              if (mediaType === "music") void metadataProfiles.refetch();
              else void preferencesQuery.refetch();
            }}
          >
            Retry settings
          </Button>
        </div>
      )}
      {error && (
        <p
          role="alert"
          className="whitespace-pre-line text-sm text-destructive"
        >
          {persisted
            ? "Title is in your library, but source tracking failed. Retry without adding again. "
            : ""}
          {error}
        </p>
      )}
      <Button
        onClick={submit}
        disabled={
          completed ||
          (persisted ? pending : disabled || (!!inLibrary && !sourceItemId))
        }
      >
        {pending
          ? "Saving…"
          : batchTitles
            ? `Add ${batchTitles.length} selected`
            : completed
              ? "In library"
              : persisted
                ? "Retry source tracking"
                : inLibrary && sourceItemId
                  ? "Update source tracking"
                  : "Add to library"}
      </Button>
    </div>
  );
}

// Embeddable content lets a search or person dialog replace its own contents,
// instead of piling another modal/focus trap on top.
export function TitleContent(props: TitleContentProps) {
  const { identity, onBack, requestAction } = props;
  const compact = props.initialView === "add" && !requestAction;
  const [pending, setPending] = useState(false);
  const [showAddSettings] = useState(
    !identity.inLibrary || !!props.sourceItemId,
  );
  const focusRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const frame = requestAnimationFrame(() =>
      focusRef.current?.focus({ preventScroll: true }),
    );
    return () => cancelAnimationFrame(frame);
  }, []);
  const details = useQuery({
    queryKey: titleKey(identity),
    queryFn: ({ signal }) => loadTitle(identity, signal),
    staleTime: 5 * 60_000,
  });
  const membership = useMembership(identity.media, !requestAction);
  const providerId =
    identity.media === "artist"
      ? details.data?.title.mbid
      : details.data?.title.tmdb_id;
  const inLibrary = identity.inLibrary || !!membership.data?.[providerId ?? ""];
  const title = details.data?.title;
  const date = title?.release_date || title?.first_air_date;
  return (
    <div
      ref={focusRef}
      tabIndex={-1}
      aria-label={`${identity.title} details`}
      className="min-w-0 max-w-full space-y-5 outline-none [overflow-wrap:anywhere]"
    >
      <div className="flex flex-wrap gap-2">
        {onBack && (
          <Button
            variant="ghost"
            size="sm"
            className="min-h-11"
            disabled={pending}
            onClick={onBack}
          >
            Back to results
          </Button>
        )}
        {!requestAction && inLibrary && !props.sourceItemId ? (
          props.onManage &&
          identity.media !== "artist" &&
          membership.data?.[providerId ?? ""] ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                props.onManage?.({
                  type: identity.media as "movie" | "series",
                  id: membership.data?.[providerId ?? ""] ?? "",
                })
              }
            >
              Manage in library
            </Button>
          ) : (
            <Badge variant="secondary">In library</Badge>
          )
        ) : null}
        {requestAction}
      </div>
      {details.isPending && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading full details…
        </p>
      )}
      {details.isError && (
        <div role="alert">
          <p className="text-sm text-destructive">{details.error.message}</p>
          <Button variant="outline" onClick={() => details.refetch()}>
            Retry details
          </Button>
        </div>
      )}
      {title && details.data && (
        <>
          {title.backdrop_path && !compact && (
            <img
              src={titleImage(title.backdrop_path, "w780")}
              alt=""
              className="max-h-52 w-full rounded-lg object-cover"
            />
          )}
          <div className="flex min-w-0 gap-4">
            {titleImage(title.poster_path || title.image_url) && (
              <img
                src={titleImage(title.poster_path || title.image_url)}
                alt=""
                className={`${compact ? "w-12 sm:w-20" : "w-20 sm:w-28"} shrink-0 self-start rounded-lg object-cover ${identity.media === "artist" ? "aspect-square" : "aspect-[2/3]"}`}
              />
            )}
            <div className="min-w-0 space-y-3">
              <h2
                className={`${compact ? "text-lg" : "text-2xl"} font-semibold`}
              >
                {title.title || title.name || identity.title}
              </h2>
              <div className="flex flex-wrap items-center gap-3 text-sm text-muted-foreground">
                {date && <span>{date}</span>}
                {title.runtime ? <span>{title.runtime} min</span> : null}
                {title.seasons ? <span>{title.seasons} seasons</span> : null}
                <TitleRating rating={title.rating} />
                {title.status && <span>{title.status}</span>}
                {title.network && <span>{title.network}</span>}
              </div>
              {!compact &&
                !!title.genres?.length &&
                identity.media !== "artist" && (
                  <div className="flex flex-wrap gap-1">
                    {title.genres.map((genre) => (
                      <Badge key={genre} variant="secondary">
                        {genre}
                      </Badge>
                    ))}
                  </div>
                )}
              {!compact && title.tagline && (
                <p className="text-sm italic text-muted-foreground">
                  {title.tagline}
                </p>
              )}
            </div>
          </div>
          {!requestAction && showAddSettings && (
            <section className="min-w-0 space-y-3">
              <h3 className="text-base font-semibold">Add to library</h3>
              <AddTitleSettings
                {...props}
                details={details.data}
                onPendingChange={(value) => {
                  setPending(value);
                  props.onPendingChange?.(value);
                }}
              />
            </section>
          )}
          <>
            {identity.media === "artist" ? (
              <ArtistMetadata artist={title} />
            ) : (
              <section className="space-y-2">
                <h3 className="text-sm font-semibold">Synopsis</h3>
                <TitleSynopsis overview={title.overview} compact={compact} />
              </section>
            )}
            {identity.media !== "artist" && (
              <details open={compact ? undefined : true}>
                <summary className="min-h-11 cursor-pointer py-3 text-sm font-medium">
                  Cast and crew
                </summary>
                {details.data.credits_error ? (
                  <div role="alert">
                    <p className="text-sm text-destructive">
                      {details.data.credits_error}
                    </p>
                    <Button variant="outline" onClick={() => details.refetch()}>
                      Retry credits
                    </Button>
                  </div>
                ) : (
                  <TitleCredits credits={details.data.credits} />
                )}
              </details>
            )}
            {identity.media === "artist" && (
              <section className="space-y-3">
                <h3 className="text-sm font-semibold">Albums</h3>
                {!details.data.albums?.length && (
                  <p className="text-sm text-muted-foreground">
                    No albums available.
                  </p>
                )}
                {details.data.albums?.map((album) => (
                  <ExternalAlbumDetails key={album.mbid} album={album} />
                ))}
              </section>
            )}
          </>
        </>
      )}
    </div>
  );
}

export function TitleDialog({
  open,
  onOpenChange,
  ...props
}: TitleContentProps & {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const focus = useTitleDialogFocus();
  const [pending, setPending] = useState(false);
  const opener = useRef(
    document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null,
  );
  const qc = useQueryClient();
  const [managing, setManaging] = useState<LibraryMediaTarget | null>(null);
  const membership = useMembership(
    props.identity.media,
    open && !props.requestAction,
  );
  const resolved = useQuery({
    queryKey: titleKey(props.identity),
    queryFn: ({ signal }) => loadTitle(props.identity, signal),
    enabled:
      open &&
      !props.requestAction &&
      !!props.identity.provider &&
      props.identity.provider !== "tmdb",
  });
  const localID =
    membership.data?.[
      props.identity.provider === "tmdb" || !props.identity.provider
        ? props.identity.id
        : (resolved.data?.title.tmdb_id ?? "")
    ];
  const automaticTarget: LibraryMediaTarget | null =
    localID && props.identity.media !== "artist" && !props.requestAction
      ? { type: props.identity.media, id: localID }
      : null;
  const target = managing ?? automaticTarget;
  const managementChanged = () => {
    void qc.invalidateQueries({ queryKey: ["title-membership"] });
    void qc.invalidateQueries({ queryKey: ["collections"] });
    void qc.invalidateQueries({ queryKey: ["discovery"] });
  };
  return (
    <>
      <Sheet
        open={open && !target}
        onOpenChange={(value) => {
          if (!pending) onOpenChange(value);
        }}
      >
        <SheetContent
          {...focus}
          className="w-full min-w-0 max-w-full overflow-y-auto p-4 sm:max-w-3xl sm:p-6"
        >
          <SheetHeader className="min-w-0 pr-8 text-left">
            <SheetTitle className="break-words">
              {props.identity.title}
            </SheetTitle>
            <SheetDescription>
              {props.requestAction
                ? "View full details before requesting this title."
                : "Title details and library settings."}
            </SheetDescription>
          </SheetHeader>
          {open && (
            <TitleContent
              key={`${props.identity.media}:${props.identity.id}`}
              {...props}
              onPendingChange={setPending}
              onManage={setManaging}
            />
          )}
        </SheetContent>
      </Sheet>
      {open && target && (
        <LibraryMediaSheet
          target={target}
          onChanged={managementChanged}
          onClose={() => {
            setManaging(null);
            managementChanged();
            onOpenChange(false);
            requestAnimationFrame(() =>
              opener.current?.focus({ preventScroll: true }),
            );
          }}
        />
      )}
    </>
  );
}

export function TitleSearchDialog({
  media,
  open,
  onOpenChange,
  existingIds,
  onAdded,
}: {
  media: TitleMedia;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  existingIds?: Set<string>;
  onAdded?: () => void;
}) {
  const focus = useTitleDialogFocus();
  const [pending, setPending] = useState(false);
  // Closing clears the search and basket, but keeps session quality preferences.
  return (
    <Sheet
      open={open}
      onOpenChange={(value) => {
        if (!pending) onOpenChange(value);
      }}
    >
      <SheetContent
        {...focus}
        className="w-full min-w-0 max-w-full overflow-y-auto p-4 sm:max-w-3xl sm:p-6"
      >
        <SheetHeader className="pr-8 text-left">
          <SheetTitle>
            Search{" "}
            {media === "movie"
              ? "movies"
              : media === "series"
                ? "TV shows"
                : "artists"}
          </SheetTitle>
          <SheetDescription>
            Add a title, or select several across searches and add them
            together.
          </SheetDescription>
        </SheetHeader>
        {open && (
          <TitleSearch
            media={media}
            existingIds={existingIds}
            onAdded={onAdded ?? (() => {})}
            onPendingChange={setPending}
          />
        )}
      </SheetContent>
    </Sheet>
  );
}

function TitleSearch({
  media,
  existingIds,
  onAdded,
  onPendingChange,
}: {
  media: TitleMedia;
  existingIds?: Set<string>;
  onAdded: () => void;
  onPendingChange: (pending: boolean) => void;
}) {
  const [term, setTerm] = useState("");
  const [selection, setSelection] = useState<{
    identity: TitleIdentity;
    view: "details" | "add";
  }>();
  const [basket, setBasket] = useState<TitleIdentity[]>([]);
  const [reviewing, setReviewing] = useState(false);
  const [pending, setPending] = useState(false);
  const [addedIds, setAddedIds] = useState<Set<string>>(new Set());
  const [notice, setNotice] = useState("");
  const markAdded = (item: TitleIdentity) => {
    setAddedIds((ids) => new Set(ids).add(item.id));
    setBasket((titles) => titles.filter((title) => title.id !== item.id));
    setNotice(`Added ${item.title} to your library.`);
  };
  const searchInput = useRef<HTMLInputElement>(null);
  const viewedTitle = useRef(false);
  const reviewingBasket = reviewing && basket.length > 0;
  useEffect(() => {
    if (selection || reviewingBasket) viewedTitle.current = true;
    else if (viewedTitle.current) searchInput.current?.focus();
  }, [selection, reviewingBasket]);
  const results = useQuery({
    queryKey: ["title-search", media, term],
    queryFn: async ({ signal }) => {
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(resolve, 350);
        signal.addEventListener(
          "abort",
          () => {
            clearTimeout(timer);
            reject(new DOMException("Aborted", "AbortError"));
          },
          { once: true },
        );
      });
      return searchTitles(media, term, signal);
    },
    enabled: term.trim().length >= 2,
  });
  const membership = useMembership(media);
  if (selection)
    return (
      <TitleContent
        key={`${selection.identity.media}:${selection.identity.id}`}
        identity={selection.identity}
        initialView={selection.view}
        onBack={() => setSelection(undefined)}
        onPendingChange={onPendingChange}
        onAdded={() => {
          markAdded(selection.identity);
          setSelection(undefined);
          onAdded();
        }}
      />
    );
  if (reviewingBasket)
    return (
      <div className="space-y-3">
        <Button
          variant="ghost"
          className="min-h-11"
          disabled={pending}
          onClick={() => setReviewing(false)}
        >
          Back to results
        </Button>
        <h2 className="text-lg font-semibold">Add selected titles</h2>
        <p className="text-sm text-muted-foreground">
          These settings apply to all selected titles.
        </p>
        <ul className="max-h-40 overflow-y-auto rounded-lg border p-3 text-sm">
          {basket.map((item) => (
            <li
              key={item.id}
              className="flex min-h-11 items-center justify-between gap-2"
            >
              <span>
                {item.title}
                {item.year ? ` (${item.year})` : ""}
              </span>
              <Button
                variant="ghost"
                className="min-h-11 shrink-0"
                disabled={pending}
                aria-label={`Remove ${item.title} from selection`}
                onClick={() =>
                  setBasket((titles) =>
                    titles.filter((title) => title.id !== item.id),
                  )
                }
              >
                Remove
              </Button>
            </li>
          ))}
        </ul>
        <AddTitleSettings
          identity={basket[0]!}
          batchTitles={basket}
          onBatchTitleAdded={markAdded}
          onPendingChange={(value) => {
            setPending(value);
            onPendingChange(value);
          }}
          onAdded={onAdded}
        />
      </div>
    );
  return (
    <div className="space-y-4">
      {notice && (
        <p role="status" className="text-sm">
          {notice}
        </p>
      )}
      {basket.length > 0 && (
        <div className="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-background p-3">
          <span className="text-sm">
            {basket.length} selected across searches
          </span>
          <div className="flex gap-2">
            <Button
              className="min-h-11"
              variant="ghost"
              onClick={() => setBasket([])}
            >
              Clear
            </Button>
            <Button className="min-h-11" onClick={() => setReviewing(true)}>
              Review selected
            </Button>
          </div>
        </div>
      )}
      <Input
        ref={searchInput}
        aria-label="Search titles"
        placeholder="Search titles…"
        value={term}
        onChange={(e) => setTerm(e.target.value)}
      />
      {results.isFetching && (
        <p role="status" className="text-sm text-muted-foreground">
          Searching…
        </p>
      )}
      {results.isError && (
        <p role="alert" className="text-sm text-destructive">
          {results.error.message}
        </p>
      )}
      {term.trim().length >= 2 &&
        results.isSuccess &&
        results.data.length === 0 && (
          <p className="text-sm text-muted-foreground">No titles found.</p>
        )}
      {results.data?.map((identity) => {
        const inLibrary =
          identity.inLibrary ||
          addedIds.has(identity.id) ||
          existingIds?.has(identity.id) ||
          !!membership.data?.[identity.id];
        const selected = { ...identity, inLibrary };
        return (
          <div
            key={identity.id}
            className="flex items-center gap-3 rounded-lg border p-3"
          >
            <label className="flex min-h-11 min-w-11 cursor-pointer items-center justify-center">
              <input
                type="checkbox"
                className="h-5 w-5 accent-accent"
                aria-label={`Select ${identity.title}`}
                disabled={inLibrary}
                checked={basket.some((title) => title.id === identity.id)}
                onChange={(event) => {
                  setReviewing(false);
                  setBasket((titles) =>
                    event.target.checked
                      ? [...titles, selected]
                      : titles.filter((title) => title.id !== identity.id),
                  );
                }}
              />
            </label>
            <button
              type="button"
              className="flex min-h-11 min-w-0 flex-1 items-center gap-3 text-left text-sm font-medium hover:underline"
              onClick={() =>
                setSelection({ identity: selected, view: "details" })
              }
            >
              {identity.poster && (
                <img
                  src={titleImage(identity.poster, "w92")}
                  alt=""
                  className="h-16 w-12 rounded object-cover"
                />
              )}
              <span>
                {identity.title}
                {identity.year ? (
                  <span className="block text-xs text-muted-foreground">
                    {identity.year}
                  </span>
                ) : null}
              </span>
            </button>
            <Button
              size="sm"
              className="min-h-11"
              variant="outline"
              disabled={inLibrary}
              onClick={() => setSelection({ identity: selected, view: "add" })}
            >
              {inLibrary ? "In library" : "Add"}
            </Button>
          </div>
        );
      })}
    </div>
  );
}
