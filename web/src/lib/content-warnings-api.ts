import { apiFetch } from "@/lib/fetch";

export interface ContentWarnings {
  item: { id: string | number; name: string };
  topics: {
    topic_id: string | number;
    topic_name: string;
    yes_sum: number;
    no_sum: number;
    num_comments: number;
  }[];
}

export interface ContentWarningComment {
  id: number;
  vote: "Yes" | "No" | "Mixed";
  trigger_description?: string;
  cue_description?: string;
}

export async function fetchContentWarnings(
  mediaType: "movie" | "series",
  mediaId: string,
  signal?: AbortSignal,
): Promise<ContentWarnings> {
  const path = `/api/v1/content-warnings/${mediaType}/${encodeURIComponent(mediaId)}`;
  const response = await apiFetch(path, { method: "GET", signal });
  if (!response.ok) {
    const message =
      response.status === 503
        ? "Content warnings are not configured. An administrator can add a DoesTheDogDie connection in Settings → Integrations → Connect."
        : response.status === 404
          ? "No unambiguous content warning match was found for this title."
          : response.status === 429
            ? "DoesTheDogDie.com rate limit reached. Try again later."
            : "Content warnings are unavailable. Try again later.";
    throw new Error(message);
  }
  const data = (await response.json()) as ContentWarnings;
  if (!data || !Array.isArray(data.topics)) {
    throw new Error("Unexpected content warnings response");
  }
  return data;
}

export async function fetchContentWarningComments(
  mediaType: "movie" | "series",
  mediaId: string,
  topicId: string | number,
  signal?: AbortSignal,
): Promise<ContentWarningComment[]> {
  const path = `/api/v1/content-warnings/${mediaType}/${encodeURIComponent(mediaId)}/topics/${encodeURIComponent(String(topicId))}/comments`;
  const response = await apiFetch(path, { method: "GET", signal });
  if (!response.ok) {
    const message =
      response.status === 404
        ? "Comments are not available for this topic."
        : response.status === 429
          ? "DoesTheDogDie.com rate limit reached. Try again later."
          : "Comments are unavailable. Try again later.";
    throw new Error(message);
  }
  const data = (await response.json()) as { comments?: unknown } | null;
  if (!data || !Array.isArray(data.comments)) {
    throw new Error("Unexpected content warning comments response");
  }
  return data.comments as ContentWarningComment[];
}
