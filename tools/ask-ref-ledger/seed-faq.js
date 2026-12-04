// Run with mongosh against the intended Ref Ledger database.
const faqs = db.getCollection("refLedgerFAQ");
faqs.createIndex(
  {question: "text", keywords: "text", answer: "text"},
  {name: "faq_text", weights: {question: 6, keywords: 4, answer: 1}}
);

const entries = [
  {
    _id: "filter-games-by-official",
    question: "How do I filter games by official?",
    keywords: ["games", "official", "filter", "crew", "partner"],
    answer: "Open Games in the mobile app, expand Official, select one or more names, and tap Apply filters. Tap Clear All Filters to reset your selections."
  },
  {
    _id: "pending-game-counts",
    question: "How do I see how many pending games I have?",
    keywords: ["pending", "games", "count", "today", "tomorrow", "seven days"],
    answer: "Open Games in the mobile app. The pending game counts show today, tomorrow, and seven calendar days including today. An assignment with multiple games contributes each game to the count."
  },
  {
    _id: "record-a-payment",
    question: "How do I record a payment for completed games?",
    keywords: ["payment", "payroll", "deduction", "completed", "association"],
    answer: "Open Payments, choose the association, and enter the payment date and amount. Select the completed assignments covered by the payment, then save. Enter a payroll deduction on the payment when it applies."
  },
  {
    _id: "add-an-official",
    question: "How do I add an official to my directory?",
    keywords: ["official", "directory", "partner", "add"],
    answer: "Open Officials from the menu, choose the add action, enter the official’s name and any contact details you want to keep, then save."
  },
  {
    _id: "filter-games-by-association",
    question: "How do I filter games by association?",
    keywords: ["association", "games", "filter", "assigning organization"],
    answer: "Open Games, choose the association you want in the Association filter, and apply the filters. Clear the association selection to see games from all associations."
  }
];

for (const entry of entries) {
  faqs.updateOne({_id: entry._id}, {$setOnInsert: {...entry, published: true}}, {upsert: true});
}
