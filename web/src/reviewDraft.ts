export type ReviewDraft = { worldId: string; pointId: string; rating: number; body: string }

const storageKey = 'peperate:review-login-draft'

export function readReviewDraft(): ReviewDraft | undefined {
  try {
    const saved = sessionStorage.getItem(storageKey)
    if (!saved) return
    const value: Partial<ReviewDraft> | null = JSON.parse(saved)
    if (value && typeof value.worldId === 'string' && typeof value.pointId === 'string' &&
      typeof value.body === 'string' && typeof value.rating === 'number' && Number.isInteger(value.rating) &&
      value.rating >= 0 && value.rating <= 5) {
      return { worldId: value.worldId, pointId: value.pointId, rating: value.rating, body: value.body }
    }
  } catch {
    // The browser may have disabled session storage.
  }
}

export function saveReviewDraft(draft: ReviewDraft) {
  sessionStorage.setItem(storageKey, JSON.stringify(draft))
}

export function clearReviewDraft(worldId: string, pointId: string) {
  const saved = readReviewDraft()
  if (saved?.worldId === worldId && saved.pointId === pointId) {
    try {
      sessionStorage.removeItem(storageKey)
    } catch {
      // Saving the review succeeded even if storage is unavailable.
    }
  }
}
