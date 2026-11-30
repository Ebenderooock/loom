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
        ? "Content warnings are not configured. An administrator can configure DoesTheDogDie in Settings → Integrations → Connect."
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
