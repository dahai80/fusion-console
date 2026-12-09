import { useEffect, useState } from "react";
import { Megaphone, X } from "lucide-react";
import type { FeedbackEntry } from "../FeedbackPage";
import type { FeedbackDraft } from "../api";

import { tl } from "../i18n";
// Stream errors offer to generate a draft. Brain suggestions already have one.
export default function FeedbackToastHost({ openFeedback }: { openFeedback: (entry: FeedbackEntry) => void }) {
  const [errText, setErrText] = useState("");
  const [suggest, setSuggest] = useState<FeedbackDraft | null>(null);

  useEffect(() => {
    const onError = (e: Event) => setErrText(((e as CustomEvent).detail as { text: string }).text);
    const onSuggest = (e: Event) => setSuggest(((e as CustomEvent).detail as { draft: FeedbackDraft }).draft);
    window.addEventListener("fc:feedback-error", onError);
    window.addEventListener("fc:feedback-suggest", onSuggest);
    return () => {
      window.removeEventListener("fc:feedback-error", onError);
      window.removeEventListener("fc:feedback-suggest", onSuggest);
    };
  }, []);

  const openPage = (entry: FeedbackEntry) => {
    setErrText("");
    setSuggest(null);
    openFeedback(entry);
  };

  if (!errText && !suggest) return null;
  const card = errText
    ? {
        title: tl("任务出错了"),
        body: errText,
        action: tl("总结此问题"),
        onAction: () => openPage({ kind: "error", text: errText }),
        dismiss: () => setErrText(""),
      }
    : {
        title: tl("大脑起草了一个 issue"),
        body: suggest!.title,
        action: tl("查看并提交"),
        onAction: () => openPage({ kind: "suggestion", draft: suggest! }),
        dismiss: () => setSuggest(null),
      };
  return (
    <div className="pointer-coarse:bottom-2 fixed bottom-4 right-4 z-40 max-w-sm rounded-2xl border border-zinc-200/80 bg-white p-4 shadow-lg dark:border-zinc-800 dark:bg-zinc-900">
      <div className="flex items-start gap-2">
        <Megaphone size={16} className="mt-0.5 shrink-0 text-indigo-500" />
        <div className="min-w-0">
          <p className="text-sm font-medium">{card.title}</p>
          <p className="mt-1 line-clamp-3 break-all text-xs text-zinc-500">{card.body}</p>
          <div className="mt-3 flex gap-2">
            <button type="button" onClick={card.onAction}
              className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500">
              {card.action}
            </button>
            <button type="button" onClick={card.dismiss}
              className="rounded-lg border border-zinc-200/80 px-3 py-1.5 text-xs text-zinc-500 hover:border-zinc-400 dark:border-zinc-800">
              {tl("忽略")}
            </button>
          </div>
        </div>
        <button type="button" aria-label="close" onClick={card.dismiss} className="ml-1 text-zinc-400 hover:text-zinc-600">
          <X size={14} />
        </button>
      </div>
    </div>
  );
}
