export function teamHref(team: string): string {
    return `/?tab=team&team=${encodeURIComponent(team)}`;
}
