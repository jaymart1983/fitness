# Fitness — Trainer & Client UI Product Design Specification

> Canonical product specification captured from user design review. Every section below maps 1-to-1 to tracked GitHub issues in `jaymart1983/fitness`.

---

## 1. Global Shell, Profile Column, Groups & Account Menu

### Top Navigation Pane
- Identical top-level navigation items for both **Trainer** and **Client**:
  1. `Dashboard`
  2. `Messages`
  3. `Program`
  4. `Schedule`
  5. `Workouts`
  6. `Equipment`
- Feature availability and actions inside each tab adapt to the user's role (`Trainer` vs `Client`) and the currently selected scope in the Trainer's Profile Column.

### Profile Column (Trainer-Only)
- Visible **only to Trainers** along the left side.
- **Unlinked Clients (Top, above Trainer's name):**
  - Displays newly registered clients who signed up without matching a Trainer's pre-added email or phone number (people looking for a trainer).
  - Trainers can **claim** an unlinked client from here.
  - **Auto-Assignment:** When a Trainer pre-adds a client's email or phone number and that client later registers (even without clicking the invite link), the system automatically assigns them to that Trainer.
- **Trainer Name (Aggregate Scope):**
  - Clicking the Trainer's own name shows aggregated data for **ALL assigned clients** across every nav tab (`Messages`, `Schedule`, etc.).
- **Assigned Clients (Indented beneath Trainer's name):**
  - Slightly indented to visually convey hierarchy under the Trainer.
  - Clicking a specific client scopes all nav tabs to that client.
- **Groups (Bottom of Profile Column):**
  - **Manual Groups** (top of Groups section): Trainer-created groups containing `n+1` clients (group training, shared goals, etc.).
  - **Automatic Gym Groups** (bottom of Groups section): Automatically created/maintained based on the preferred gym saved in client profiles (multiple clients at the same gym are grouped together automatically).

### Profile Avatar & Account Menu (Top-Left)
- Round avatar icon in the top-left showing the Trainer or Client profile picture, with a **Notifications** indicator badge.
- Clicking opens **Account** & Notifications:
  - Personal details: address, email, phone number, profile picture
  - Preferred Gym lookup tool (Clients)
  - Email / SMS / Chat notification & opt-in/opt-out preferences
  - Security: reset password / auth settings, past login history
  - Payment information *(future)*: billing method for Clients, payout method for Trainers

---

## 2. Dashboard
- Initially shared layout for both Trainer and Client (upcoming workouts, active session shortcut, recent/priority messages, pending items).
- Structured to support Trainer-specific aggregate widgets later (unlinked clients, pending AI equipment reviews, canceled sessions, check-in feed).

---

## 3. Messages (Thread-Based Omnichannel)

### Email Addressing & Anti-Spam Policy
- Outbound app-direct emails use `coach+<trainer-name>@fitness.example.com` (or linked Trainer Gmail).
- Inbound email on `fitness.example.com` **strictly accepts only registered client email addresses** to eliminate spam/clutter in the Messages inbox.

### Trainer View
- **Three channel panes:** `Email`, `SMS`, and `Chat` (where `Chat` is the PWA/web portal push messaging channel).
- **When Trainer profile is selected (Aggregate):**
  - Shows all message threads across all assigned clients.
  - Compose supports multi-recipient (`n+1`) client picker; messages are dispatched **individually** to each selected client.
  - Clients who opted out of Email or SMS are **grayed out** in the recipient picker for those channels.
- **When a specific Client is selected:**
  - No recipient picker is shown.
  - If the client opted out of Email, SMS, or Chat, that channel pane is **grayed out** so the Trainer cannot accidentally message them on an opted-out channel.
- **Chat → Email/SMS Mirroring & Deduplication:**
  - Clients can opt into receiving Email and/or SMS notifications whenever the Trainer sends a Chat message, and replying to that Email/SMS routes directly back into the **Chat** pane.
  - **Scheduled Messages:** Triggered at a specific date/time OR relative (`X` hours/days before a scheduled workout). When on the Trainer profile, Trainer can target specific clients, groups, or **`ALL`** (which automatically includes future newly-added clients).
  - **Deduplication Rule:** When a scheduled message selects multiple channels (e.g. `Email` + `SMS` + `Chat`) AND a client has Chat→Email/SMS mirroring enabled, **do not send a duplicate Email or SMS** from the Chat mirror — the client receives at most 1 Email and 1 SMS.

### Client View
- **Single unified thread pane** combining Chat, Email, and SMS, with each message displaying its channel badge.
- Replying via Email or SMS appears in the thread as an Email/SMS reply.
- Clicking an unanswered Email or SMS in the app and replying routes the reply to the Trainer's **Chat** pane annotated *"Replying to email/SMS message"*, and marks the original Email/SMS thread on the Trainer's side with *"Replied via chat message"*.

### In-Workout Priority Chat
- Inside an active scheduled workout, a **"Message Trainer"** button opens Chat and tags the thread as initiated from inside a scheduled workout, surfacing it with **higher priority** on the Trainer's side.

---

## 4. Program (Reverse-Chronological Goal & Plan Thread)
- **Thread-based history (newest at top):** Prior client goals and prior trainer plans stay intact and readable as you scroll down.
- **Workflow:**
  1. Trainer's Plan sits at the top, followed by Client Goals below.
  2. When the Client edits their goals, the updated Goals entry is inserted at the top, and the Trainer is notified & prompted to review, edit, and save an updated Plan.
  3. Saving the updated Plan inserts it at the top above the Client's recent goal change.
- **Trainer Capabilities:**
  - Writes a tailored text-based program statement referencing the client's goals and displays all scheduled workouts.
  - Builds initial recurring schedule rules here (e.g., *Every Monday & Thursday at 9:00 AM for 3 months*) which auto-create all future scheduled sessions on save.
  - Editing the recurring schedule updates **only future session dates/times** without overwriting workouts already assigned to those future sessions.
- **Client Capabilities:**
  - Adds and edits personal goals (notifying Trainer on change) and views the full history of prior goals and trainer plans.

---

## 5. Schedule (Calendar & List Views + Active Workout Mode)

### Trainer View
- Aggregate view (all clients' sessions) when Trainer profile is selected; single-client view when a client is selected.
- Can add, edit, and delete sessions.
- **Program Linkage:** All trainer-created schedules must link to a Program.
- **Session Structure:**
  - **Primary Workouts** (must complete) and **Optional Workouts** (if finished before scheduled time ends).
  - **Required Focus Brief:** Every scheduled session includes a paragraph, video, or audio clip from the Trainer explaining what to focus on.
  - **Rep & Weight Goals + Smart Pre-Fill:** Trainer sets rep/weight targets for each workout. If the client has completed that workout before, pre-fill their **prior recorded reps & weight** instead of the workout default, clearly indicate that **prior numbers were used**, and let the Trainer expand the workout to inspect full prior session history.

### Client View
- Same calendar/list visibility as Trainer, except Clients **cannot delete** Program-linked sessions.
- Clients can **reschedule** or **cancel** Program-linked sessions (canceling keeps the session on the schedule marked canceled and notifies the Trainer).
- **Gym Check-In + Location:** Check-In button captures geolocation (`navigator.geolocation`) and compares against the client's preferred gym lookup profile so the Trainer can verify attendance.
- **Client Self-Scheduled Workouts & AI Workout Builder:**
  - Adding a session defaults to the current date and next closest 15-minute slot.
  - Client can select a generic workout, pick from Trainer-approved workouts, or use **AI Workout Generation** (leveraging prior workout history, active Program plan, and available workouts/equipment).
- **Active Workout PWA Default Mode:**
  - When opening the PWA or web app **during** a scheduled workout window, the app automatically routes directly to that active scheduled workout so the client can immediately **Check In**, log reps/weights, and tap **Message Trainer** (high-priority in-workout chat).

---

## 6. Workouts (Reusable Library & Global Catalog)
- Reusable workouts linked to `n+1` Equipment items, with **default rep & weight** settings.
- **Trainer:**
  - Adds text, pictures, video (via Multi-Clip Video Studio), and audio describing proper form and equipment usage.
  - **Global vs. Private:** Can publish to the **Global Catalog** (stays available to other trainers even if the author leaves or is deactivated) or keep private.
  - **Client Visibility Picker:** Assign to `ALL` (auto-includes future clients) or specific individual clients/groups.
- **Client:**
  - Sees only workouts assigned to them (manually or via `ALL`), read-only, with full form media and their own prior session recorded reps & weights.

---

## 7. Equipment (Global Generic Catalog + Trainer Overrides + Client AI Review Queue)
- Preloaded with a **Global Generic Equipment** catalog (dumbbells, kettlebells, barbells, jump rope, mat, etc.) kept as generic as possible, supporting **multiple brand/variation photos** per equipment item.
- **Trainer:**
  - Can add new equipment (Global or Private).
  - Can **modify/override** a Global equipment item into a Trainer-private copy (replaces the global version for that trainer only).
  - Can make **additive edits** to Global equipment (e.g., adding brand-variation photos or trainer comments).
- **Client:**
  - Cannot directly add/publish equipment.
  - Uploads photos or videos of gym/home equipment → **AI Parser** attempts to match/link existing equipment or draft a new equipment entry → submitted to the **Trainer Review Queue** to review, edit, merge (e.g., add brand photo to existing global/private equipment), approve, or delete.
