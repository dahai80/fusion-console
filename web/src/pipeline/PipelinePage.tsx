import { useEffect, useRef, useState } from "react";
import { Loader2 } from "lucide-react";
import { api, type PipelineAccess, type PipelineSetup } from "../api";
import { AccessGate, SetupWizard } from "./Onboarding";
import Workbench from "./Workbench";

import { tl } from "../i18n";
// The page decides what to show; the user never switches modes:
// no invite -> invite gate; never set up -> 3-step wizard (step 1 runs by
// itself); set up -> workbench (a status dot handles health afterwards).
export default function PipelinePage() {
    const [access, setAccess] = useState<PipelineAccess | null>(null);
    const [setup, setSetup] = useState<PipelineSetup | null>(null);
    const [wizard, setWizard] = useState<boolean | null>(null);
    const [wizardStart, setWizardStart] = useState(0);
    const running = useRef(false);

    useEffect(() => {
        const url = new URL(window.location.href);
        const inv = url.searchParams.get("pipeline_invite");
        const strip = () => {
            url.searchParams.delete("pipeline_invite");
            window.history.replaceState(null, "", url.toString());
        };
        (inv ? api.pipelineAccessRedeem(inv).finally(strip) : api.pipelineAccess())
            .then(setAccess)
            .catch(() => api.pipelineAccess().then(setAccess).catch(() => setAccess({ allowed: false, reason: tl("读取 Pipeline 状态失败，请刷新重试") })));
    }, []);

    // Setup snapshot: fast poll while the setup job runs, slow otherwise.
    useEffect(() => {
        if (!access?.allowed) return;
        let stop = false;
        let timer: ReturnType<typeof setTimeout>;
        const tick = () => {
            api.pipelineSetup()
                .then((s) => { if (!stop) { running.current = s.running; setSetup(s); } })
                .catch(() => undefined)
                .finally(() => { if (!stop) timer = setTimeout(tick, running.current ? 1200 : 15000); });
        };
        tick();
        return () => { stop = true; clearTimeout(timer); };
    }, [access?.allowed]);

    const onSetup = (s: PipelineSetup) => { running.current = s.running; setSetup(s); };

    useEffect(() => {
        if (setup && wizard === null) {
            setWizard(!setup.enabled);
            setWizardStart(setup.ready ? 1 : 0);
        }
    }, [setup, wizard]);

    if (!access) return <Center />;
    if (!access.allowed) return <AccessGate access={access} onUnlocked={setAccess} />;
    if (!setup || wizard === null) return <Center />;
    if (wizard) {
        return (
            <SetupWizard setup={setup} startAt={wizardStart} onSetup={onSetup}
                onDone={() => { setWizard(false); api.pipelineSetup().then(onSetup).catch(() => undefined); }} />
        );
    }
    return <Workbench setup={setup} onSetup={onSetup} onRewizard={() => { setWizardStart(setup.ready ? 1 : 0); setWizard(true); }} />;
}

function Center() {
    return <div className="flex h-full items-center justify-center text-sm text-zinc-500"><Loader2 className="mr-2 h-4 w-4 animate-spin" />{tl("加载 Pipeline…")}</div>;
}
