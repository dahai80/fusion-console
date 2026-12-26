export type ProjectCard = {
    project_id: string;
    code: string;
    title: string;
    status: string;
    state: string;
    stage_id: string;
    stage_name: string;
    worker: string;
    completed_stages: number;
    total_stages: number;
    tokens_in: number;
    tokens_out: number;
    model_cost: number;
    cost_recorded: boolean;
    quote_price?: string | null;
    created_at?: string;
    warnings?: string[];
};

export type DashboardProjects = {
    source: string;
    fetched_at?: string;
    projects?: ProjectCard[];
    finance?: {
        order_count: number;
        quoted_project_count: number;
        project_count: number;
        order_amount?: number | null;
        model_cost?: number | null;
        cost_project_count: number;
        revenue?: number | null;
        other_costs?: number | null;
        profit?: number | null;
        profit_margin?: number | null;
        status: string;
        currency?: string;
    };
    warnings?: string[];
};

export function financeMetric(value?: number | null, options?: Intl.NumberFormatOptions): string {
    if (value === null || value === undefined) return "—";
    return new Intl.NumberFormat("zh-CN", options).format(value);
}

export function moneyMetric(value?: number | null, currency = "CNY"): string {
    return financeMetric(value, { style: "currency", currency: currency.trim().toUpperCase() || "CNY", maximumFractionDigits: 2 });
}

export function openProjectCards<T extends { status: string }>(projects: T[]): T[] {
    return projects.filter((project) => project.status === "active");
}

export function projectProgress(completed: number, total: number): number {
    if (total <= 0) return 0;
    return Math.max(0, Math.min(100, Math.round(completed / total * 100)));
}

export function shouldReadDashboardProjects(tab: string, visibility: DocumentVisibilityState): boolean {
    return tab === "projects" && visibility === "visible";
}

export function projectsState(data?: Partial<DashboardProjects> | null, error?: string | null): "error" | "offline" | "empty" | "ready" {
    if (error) return "error";
    if (!data || data.source !== "api") return "offline";
    return data.projects?.length ? "ready" : "empty";
}
