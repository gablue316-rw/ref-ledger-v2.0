import {renderAskGameActions} from './ask-game-actions.js';

const form = document.getElementById('help-form');
const result = document.getElementById('help-result');
const submit = form.querySelector('button');

form.addEventListener('submit', async event => {
    event.preventDefault();
    const question = form.elements.question.value.trim();
    if (!question || submit.disabled) return;
    submit.disabled = true;
    result.textContent = 'Searching help…';
    try {
        const response = await fetch('/api/ask-ref-ledger', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({question})
        });
        if (response.status === 401) throw new Error('Please sign in again.');
        if (!response.ok) throw new Error('Help is temporarily unavailable. Please try again.');
        const {answer, articles, gameFilters, canCreate} = await response.json();
        result.replaceChildren();
        if (gameFilters?.length) {
            renderAskGameActions(result, gameFilters, {
                canCreate,
                openCatalog: (kind, values, onSaved) => window.openInlineCatalog(kind, values, onSaved),
                showGames: (filters, created) => {
                    const target = new URL('/dashboard', window.location.origin);
                    const params = new URLSearchParams(filters);
                    for (const name of created) params.append('added', name);
                    target.hash = 'ask-games?' + params;
                    window.location.assign(target);
                },
                editQuestion: () => form.elements.question.focus()
            });
            return;
        }
        if (!articles.length) result.textContent = 'No matching help articles. Try different keywords.';
        if (answer) {
            const summary = document.createElement('p');
            summary.textContent = answer;
            result.append(summary);
        }
        for (const {question, answer} of articles) {
            const article = document.createElement('article');
            const title = document.createElement('h2');
            const body = document.createElement('p');
            title.textContent = question;
            body.textContent = answer;
            article.append(title, body);
            result.append(article);
        }
    } catch (error) {
        result.textContent = error.message;
    } finally {
        submit.disabled = false;
    }
});
