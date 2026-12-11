/** How often the open Limits page reloads its usage. */
export const USAGE_REFRESH_MS = 30_000;

/**
 * How often the backend reporter writes usage to the KoraTenant status, so how far a shown count
 * can lag the real one. It mirrors the reporter's interval in kora-agents.
 */
export const USAGE_REPORT_MS = 15_000;
