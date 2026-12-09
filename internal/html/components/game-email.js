let activeDialog;

export function closeGameEmail() {
    activeDialog?.close();
}

export function appendGameEmailButton(container, label, open, group) {
    const button = document.createElement("button");
    button.type = "button";
    button.title = label;
    button.setAttribute("aria-label", label);
    const icon = document.createElement("span");
    icon.setAttribute("aria-hidden", "true");
    icon.textContent = group ? "📧" : "✉";
    button.append(icon);
    button.onclick = open;
    container.append(button);
}

export async function openGameEmail(game, kind, officialId, request) {
    if (activeDialog?.open) return;
    const dialog = document.createElement("dialog");
    dialog.className = "game-editor";
    dialog.id = "game-email-dialog";
    dialog.setAttribute("aria-labelledby", "game-email-title");
    const form = document.createElement("form");
    const title = document.createElement("h2");
    title.id = "game-email-title";
    title.textContent = kind === "assignor" ? "Email assignor" : kind === "official" ? "Email official" : "Email officials";

    const recipients = document.createElement("fieldset");
    const legend = document.createElement("legend");
    legend.textContent = "Recipients";
    recipients.append(legend);
    const subject = document.createElement("input");
    subject.required = true;
    subject.maxLength = 200;
    subject.value = `Game ${game.id} · ${game.association}`;
    const message = document.createElement("textarea");
    message.required = true;
    message.maxLength = 10000;
    message.rows = 6;
    const labeled = (text, control) => {
        const row = document.createElement("div");
        const label = document.createElement("label");
        label.append(text, document.createElement("br"), control);
        row.append(label);
        return row;
    };
    const status = document.createElement("p");
    status.setAttribute("role", "status");
    status.textContent = "Loading contacts…";

    const send = document.createElement("button");
    send.type = "submit";
    send.textContent = "Send";
    send.disabled = true;
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.textContent = "Cancel";
    const controls = document.createElement("div");
    controls.append(send, cancel);
    form.append(title, recipients, labeled("Subject", subject), labeled("Message", message), status, controls);
    dialog.append(form);
    document.body.append(dialog);
    activeDialog = dialog;
    dialog.addEventListener("close", () => {
        dialog.remove();
        if (activeDialog === dialog) activeDialog = null;
    });
    cancel.onclick = () => dialog.close();
    let sending = false;
    dialog.addEventListener("cancel", event => {
        if (sending) event.preventDefault();
    });
    dialog.showModal();

    const query = new URLSearchParams({gameId: game.id, association: game.association, kind});
    if (officialId) query.set("officialId", officialId);
    try {
        const contacts = await request(query, "GET");
        if (!dialog.open) return;
        const choices = contacts.map(contact => {
            const row = document.createElement("div");
            const label = document.createElement("label");
            const input = document.createElement("input");
            input.type = "checkbox";
            input.value = contact.id;
            input.checked = contact.hasEmail;
            input.disabled = !contact.hasEmail;
            input.addEventListener("change", () => {
                send.disabled = !choices.some(choice => choice.checked);
            });
            label.append(input, contact.name + (contact.hasEmail ? "" : " (no email on file)"));
            row.append(label);
            recipients.append(row);
            return input;
        });
        send.disabled = !choices.some(choice => choice.checked);
        status.textContent = send.disabled
            ? "Add an email address in Officials or Associations and reopen this form."
            : "";
        let previousDraft;
        let requestId;
        form.onsubmit = async event => {
            event.preventDefault();
            if (sending || send.disabled) return;
            const draft = {
                recipients: choices.filter(choice => choice.checked).map(choice => choice.value),
                subject: subject.value.trim(),
                message: message.value.trim(),
            };
            if (!draft.subject || !draft.message) {
                status.textContent = "Enter a subject and message.";
                return;
            }
            const signature = JSON.stringify(draft);
            if (signature !== previousDraft) {
                // Keep the same key when retrying an unchanged submission.
                requestId = globalThis.crypto.randomUUID?.() || Array.from(globalThis.crypto.getRandomValues(new Uint8Array(16)),
                    byte => byte.toString(16).padStart(2, "0")).join("");
                previousDraft = signature;
            }
            sending = send.disabled = cancel.disabled = recipients.disabled = subject.disabled = message.disabled = true;
            status.textContent = "Sending…";
            try {
                const {accepted} = await request(query, "POST", {...draft, requestId});
                status.textContent = `Submitted for delivery to ${accepted} ${accepted === 1 ? "recipient" : "recipients"}.`;
                send.hidden = true;
                cancel.textContent = "Close";
            } catch (error) {
                status.textContent = error.message;
                send.disabled = recipients.disabled = subject.disabled = message.disabled = false;
            } finally {
                sending = cancel.disabled = false;
            }
        };
    } catch (error) {
        if (dialog.open) status.textContent = error.message;
    }
}
