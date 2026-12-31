// What the Advertising API answers and takes (docs/ADVERTISING.md), beside
// the overview and connections in model.ts. Amounts are whole millionths of
// their currency.
import type { CampaignState, NetworkId } from "./model";

/** Kept is what every kept thing has; a new one leaves it empty. */
export type Kept = {
  id: string;
  revision: number;
  createdBy: string;
  updatedBy: string;
  updatedAt: string;
};

export type Level3 = "campaign" | "set" | "ad";
export type JobState =
  | "approval"
  | "queued"
  | "working"
  | "done"
  | "failed"
  | "unsure"
  | "declined"
  | "cancelled";
export type ReviewState = "none" | "asked" | "approved" | "changes";
export type AdLink = {
  assetId: string;
};
export type AdPicture = {
  id: string;
  asset: string;
  cover: string;
  sets: string[];
  why?: string;
};
export type AdRow = {
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  id: string;
  name: string;
  campaignId: string;
  campaign: string;
  setId: string;
  set: string;
  state: CampaignState;
  networkState: string;
  message: string;
  headline: string;
  body: string;
  link: string;
  assetId: string;
  firstAt: string | null;
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type AdSet = {
  id: string;
  externalId: string;
  name: string;
  goal: string;
  pixel: Named;
  event: string;
  credit: string;
  budget: number;
  places: Named[];
  leaveOut: Named[];
  ageFrom: number;
  ageTo: number;
  gender: "all" | "women" | "men";
  include: Named[];
  exclude: Named[];
  interests: Named[];
  languages: Named[];
  devices: string[];
  placements: string[];
  broaden: boolean;
};
export type AdText = {
  id: string;
  headline: string;
  text: string;
  description: string;
  source: string;
};
export type Approval = {
  start: "always" | "above" | "never";
  startAbove: number;
  raise: "always" | "above" | "never";
  raisePercent: number;
};
export type Asset = {
  id: string;
  name: string;
  kind: "image" | "video" | "audio";
  source: "made" | "uploaded" | "imported" | "saved";
  mime: string;
  size: number;
  width: number;
  height: number;
  bundle: string;
  sizeName: string;
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  headline: string;
  body: string;
  button: string;
  prompt: string;
  details: Details;
  tags: Record<string, string>;
  analysis: "none" | "running" | "ready" | "checked" | "failed";
  analysisError: string;
  analysisModel: string;
  winner: boolean;
  category: string;
  notes: string;
  blueprint: Blueprint | null;
  rights: string;
  revision: number;
  madeBy: string;
  madeAt: string;
  archivedAt: string | null;
  mayEdit: boolean;
};
export type AssetChange = {
  revision: number;
  name: string | null;
  brandId: string | null;
  productId: string | null;
  headline: string | null;
  body: string | null;
  button: string | null;
  details: Details | null;
  tags: Record<string, string> | null;
  winner: boolean | null;
  category: string | null;
  notes: string | null;
  rights: string | null;
  blueprint: Blueprint | null;
};
export type AssetChoice = {
  ids: string[];
  archived: boolean;
};
export type AssetEvent = {
  at: string;
  who: string;
  action: string;
  change: Record<string, unknown>;
};
export type Block = Kept & {
  what: "company" | "word";
  value: string;
  why: string;
};
export type Blueprint = {
  layout: string;
  story: string;
  text: string;
  triggers: string[];
  style: string;
};
export type Brakes = {
  queuePaused: boolean;
  queueBy: string;
  stopped: boolean;
  stoppedBy: string;
  stoppedAt: string | null;
  why: string;
};
export type Brand = Kept & {
  name: string;
  main: string;
  second: string;
  accent: string;
  font: string;
  logo: string;
  voice: string;
  never: string[];
  smallPrint: string;
};
export type Brief = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
};
export type Bundle = {
  key: string;
  assets: Asset[];
};
export type Catalog = {
  styles: Style[];
  prompts: Prompt[];
  shapes: Shape[];
  moods: string[];
  cameras: string[];
  makers: ImageMaker[];
  ai: boolean;
};
export type Change = {
  accountId: string;
  level: Level3;
  id: string;
  action: "start" | "pause" | "budget" | "negatives";
  budget: number;
  was: number;
  reason: string;
  confirm: boolean;
  keywords: Keyword[];
  name: string;
  after?: string;
  at?: string | null;
  amount: number;
  rule?: string;
  targets?: string[];
  kind?: string;
};
export type Check = {
  state: "ok" | "warning" | "error";
  title: string;
  part: string;
};
export type Choice = {
  code?: string;
  id: string;
  name: string;
  kind: string;
  about: string;
};
export type Client = {
  id: number;
  name: string;
};
export type ClientDay = {
  day: string;
  spend: number;
  results: number;
};
export type ClientInput = {
  tenantId: number;
};
export type ClientLine = {
  name: string;
  state: string;
  headline?: string;
  body?: string;
  picture?: string;
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type ClientPeriod = {
  days: number;
  since: string;
  until: string;
  total: ClientSum;
  before: ClientSum;
  series: ClientDay[];
  campaigns: ClientLine[];
  ads: ClientLine[];
};
export type ClientReport = {
  id: string;
  account: string;
  network: NetworkId;
  currency: string;
  readAt: string;
  periods: ClientPeriod[];
};
export type ClientSum = {
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type Column = {
  id: string;
  name: string;
  group: string;
  kind: "text" | "count" | "money" | "percent" | "times" | "seconds" | "time";
};
export type Comment = {
  id: string;
  x: number | null;
  y: number | null;
  text: string;
  by: string;
  at: string;
  doneBy: string;
  task: string;
  mine: boolean;
};
export type CommentChange = {
  done: boolean | null;
  task: string | null;
};
export type Company = Kept & {
  name: string;
  page: string;
  topic: string;
  notes: string;
};
export type CompanyRow = {
  id: string;
  revision: number;
  name: string;
  page: string;
  topic: string;
  notes: string;
  ads: number;
  running: number;
  saved: number;
  longest: number;
  lastAt: string;
};
export type Concept = {
  headline: string;
  body: string;
  button: string;
  banned: string[];
  picture: string;
  prompt: string;
};
export type Condition = {
  metric: string;
  is: "below" | "above";
  value: number;
  days: number;
};
export type Copy = {
  headline: string;
  body: string;
  button: string;
  banned: string[];
};
export type CopyInput = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
  count: number;
};
export type CopyList = {
  copies: Copy[];
};
export type Details = {
  talent: string;
  gender: string;
  background: string;
  camera: string;
  lighting: string;
  composition: string;
  colors: string;
  style: string;
  angle: string;
};
export type Draft = Kept & {
  accountId: string;
  name: string;
  state: "draft" | "publishing" | "failed" | "published";
  jobId: string;
  campaignId: string;
  objective: string;
  special: string[];
  specialCountries: string[];
  budgetAt: "campaign" | "set";
  budget: number;
  bid: string;
  bidAmount: number;
  start: string;
  end: string;
  launch: boolean;
  sets: AdSet[];
  page: Named;
  instagram: Named;
  link: string;
  tracking: string;
  button: string;
  namePattern: string;
  pictures: AdPicture[];
  texts: AdText[];
  pairs: Pair[];
  search: SearchPart;
  identity: Identity;
};
export type DrawInput = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
  copies: Copy[];
  count: number;
  shapes: string[];
  provider: string;
  model: string;
  prompt: string;
  usePictures: boolean;
};
export type Drawing = {
  id: string;
  state: "running" | "done" | "stopped" | "failed";
  message: string;
  total: number;
  made: number;
  failed: number;
  input: DrawInput;
  copies: Copy[];
  bundles: Bundle[];
  by: string;
  at: string;
};
export type Experiment = Kept & {
  name: string;
  question: string;
  accountId: string;
  level: Level3;
  sides: Side[];
  metric: string;
  needed: number;
  days: number;
  pause: boolean;
  state: "running" | "decided" | "open" | "stopped";
  startedAt: string;
  endedAt: string | null;
  winner: number;
  result: string;
  ownerId: string;
};
export type ExperimentRow = Kept & {
  name: string;
  question: string;
  accountId: string;
  level: string;
  sides: Side[];
  metric: string;
  needed: number;
  days: number;
  pause: boolean;
  state: string;
  startedAt: string;
  endedAt: string | null;
  winner: number;
  result: string;
  ownerId: string;
  account: string;
  currency: string;
  now: SideNow[];
  percent: number;
  daysLeft: number;
  endsOn: string;
  chance: number;
  mayEdit: boolean;
};
export type FieldInput = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
  field: string;
  value: string;
};
export type FieldText = {
  value: string;
  banned: string[];
};
export type Figures = {
  spend: number;
  impressions: number;
  reach: number;
  clicks: number;
  linkClicks: number;
  outbound: number;
  landings: number;
  results: number;
  leads: number;
  purchases: number;
  value: number;
  engagement: number;
  plays3: number;
  thru: number;
  p25: number;
  p50: number;
  p75: number;
  p95: number;
  p100: number;
  watchMs: number;
};
export type Found = {
  id: string;
  name: string;
  at: string | null;
};
export type FoundAd = {
  id: string;
  library: string;
  page: string;
  company: string;
  headline: string;
  body: string;
  link: string;
  button: string;
  places: string[];
  country: string;
  startedOn: string;
  endedOn: string;
  days: number;
  topic: string;
  seen: number;
  firstAt: string;
  lastAt: string;
  savedAt: string | null;
  savedBy: string;
  notes: string;
  assetId: string;
  new: boolean;
};
export type FoundInput = {
  company: string;
  headline: string;
  body: string;
  link: string;
  button: string;
  address: string;
  startedOn: string;
  topic: string;
  notes: string;
  assetId: string;
  saved: boolean;
};
export type FoundList = {
  ads: FoundAd[];
  total: number;
  companies: number;
  new: number;
  repeats: number;
  blocked: number;
  usage: Research;
};
export type HookAddress = {
  address: string;
};
export type Identity = {
  id: string;
  kind: string;
  center: string;
  name: string;
};
export type ImageMaker = {
  provider: string;
  title: string;
  locality: string;
  models: ImageModel[];
  starts: boolean;
  usable: boolean;
  why?: string;
};
export type ImageModel = {
  model: string;
  micros: number | null;
};
export type ImportRules = {
  minutes: number;
  days: number;
  fullDays: number;
};
export type Job = {
  id: string;
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  kind: "publish" | "change";
  title: string;
  note: string;
  state: JobState;
  message: string;
  steps: Step[];
  done: number;
  draftId: string;
  madeBy: string;
  rule: string;
  reason: string;
  approvalId: string;
  approvedBy: string;
  madeAt: string;
  nextAt: string | null;
  endedAt: string | null;
  attempts: number;
  mine: boolean;
};
export type Keyword = {
  text: string;
  match: "broad" | "phrase" | "exact";
};
export type Library = {
  total: number;
  bundles: Bundle[];
  makers: string[];
  categories: string[];
  tags: string[];
  usedBytes: number;
  mostBytes: number;
};
export type Limit = {
  network: NetworkId | "";
  accountId: string;
  currency: string;
  amount: number;
};
export type LimitList = {
  month: string;
  limits: LimitUse[];
  brakes: Brakes;
  manage: boolean;
};
export type LimitUse = {
  network: NetworkId | "";
  accountId: string;
  currency: string;
  amount: number;
  name: string;
  spent: number;
  course: number;
  promised: number;
  passesOn: string;
};
export type Matching = {
  way: string;
  sets: number;
};
export type Metric = {
  id: string;
  name: string;
  kind: string;
  low: boolean;
};
export type Named = {
  id: string;
  name: string;
  kind?: string;
  radius?: number;
  unit?: string;
};
export type NetworkForm = {
  network: NetworkId;
  objectives: Objective[];
  buttons: Option[];
  placements: Option[];
  special: Option[];
  credits: Option[];
  bids: Option[];
  devices: Option[];
};
export type NetworkUse = {
  network: NetworkId;
  day: string;
  reads: number;
  writes: number;
  left: number;
  heldUntil: string | null;
  why: string;
};
export type Numbers = {
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type Objective = {
  id: string;
  name: string;
  goals: Option[];
  events: Option[];
};
export type Option = {
  id: string;
  name: string;
};
export type Pace = {
  gapSeconds: number;
  perMinute: number;
  perDay: number;
  retries: number;
  pausePercent: number;
};
export type Pair = {
  picture: string;
  text: string;
  name: string;
};
export type Pattern = {
  traits: Trait[];
  ads: number;
  wins: number;
  expected: number;
  p: number;
  q: number;
  strong: boolean;
  better: boolean;
  value: unknown;
  others: unknown;
  currency: string;
  assets: string[];
};
export type PatternLimits = {
  clicks: number;
  ads: number;
  group: number;
  groupResults: number;
  winners: number;
  chance: number;
  settled: number;
};
export type Patterns = {
  metric: string;
  since: string;
  until: string;
  patterns: Pattern[];
  tested: number;
  eligible: number;
  winners: number;
  groups: number;
  unlinked: number;
  repeated: number;
  limits: PatternLimits;
  makers: string[];
};
export type PlannedAd = {
  set: string;
  picture: string;
  text: string;
  name: string;
};
export type Preflight = {
  checks: Check[];
  ready: boolean;
  ads: PlannedAd[];
  campaigns: number;
  sets: number;
  daily: number;
  limits: LimitUse[];
  left: number | null;
  approval: string;
  startsAt: string;
};
export type Preset = Kept & {
  name: string;
  topic: string;
  network: NetworkId;
  draft: Draft;
};
export type Product = Kept & {
  brandId: string;
  name: string;
  description: string;
  link: string;
  pictures: string[];
};
export type Profile = Kept & {
  name: string;
  brands: string[];
  who: string;
  problem: string;
  goal: string;
};
export type Prompt = Kept & {
  name: string;
  use: "copy" | "field" | "read" | "build" | "image" | "script" | "other";
  description: string;
  variables: string[];
  text: string;
  notes: string;
};
export type PublishInput = {
  revision: number;
};
export type Queue = {
  jobs: Job[];
  total: number;
  brakes: Brakes;
  use: NetworkUse[];
  counts: Record<string, number>;
};
export type QueueSwitch = {
  paused: boolean;
};
export type RemixInput = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
  blueprint: Blueprint | null;
};
export type Report = {
  since: string;
  until: string;
  columns: Column[];
  rows: ReportRow[];
  total: number;
  totals: ReportTotal[];
};
export type ReportRow = {
  id: string;
  name: string;
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  campaign: string;
  assetId: string;
  wornOut: boolean;
  values: Record<string, unknown>;
};
export type ReportTotal = {
  currency: string;
  count: number;
  values: Record<string, unknown>;
};
export type Research = {
  limit: number;
  used: number;
  left: number;
  minutes: number;
  ready: boolean;
  countries: string[];
  days: ResearchDay[];
  runs: ResearchRun[];
};
export type ResearchDay = {
  day: string;
  searches: number;
  calls: number;
  found: number;
  kept: number;
};
export type ResearchRun = {
  at: string;
  searchId: string;
  name: string;
  country: string;
  by: string;
  calls: number;
  found: number;
  new: number;
  repeats: number;
  blocked: number;
  message: string;
};
export type Result = {
  id: string;
  sourceId: string;
  source: string;
  kind: string;
  value: number | null;
  currency: string;
  network: NetworkId;
  accountId: string;
  ad: string;
  adName: string;
  at: string;
  state: "kept" | "waiting" | "sent" | "refused";
  message: string;
  sentAt: string | null;
};
export type Review = {
  state: ReviewState;
  by: string;
  at: string | null;
  note: string;
  comments: Comment[];
};
export type ReviewInput = {
  state: ReviewState;
  note: string;
};
export type Rule = Kept & {
  name: string;
  state: "off" | "dry" | "on";
  accounts: string[];
  level: Level3;
  words: string;
  when: "numbers" | "page";
  conditions: Condition[];
  currency: string;
  then: "pause" | "budget" | "suggest";
  percent: number;
  most: number;
  again: boolean;
  ownerId: string;
};
export type RuleHit = {
  id: string;
  ruleId: string;
  rule: string;
  at: string;
  accountId: string;
  level: Level3;
  thingId: string;
  name: string;
  action: string;
  state: "would" | "done" | "refused" | "suggested" | "undone";
  message: string;
  jobId: string;
  assetId: string;
  copies: Copy[];
};
export type RuleList = {
  rules: RuleRow[];
  metrics: Metric[];
};
export type RuleRow = Kept & {
  name: string;
  state: string;
  accounts: string[];
  level: string;
  words: string;
  when: string;
  conditions: Condition[];
  currency: string;
  then: string;
  percent: number;
  most: number;
  again: boolean;
  ownerId: string;
  owner: string;
  last: RuleHit | null;
  hits: number;
  problem: string;
  mayEdit: boolean;
};
export type Scene = {
  id: string;
  assetId: string;
  shows: string;
  words: string;
  say: string;
  seconds: number;
  move: "none" | "in" | "out" | "left" | "right";
  sound: string;
};
export type Script = {
  name: string;
  button: string;
  scenes: Scene[];
  banned: string[];
};
export type ScriptInput = {
  brandId: string;
  productId: string;
  profileId: string;
  styleId: string;
  winnerId: string;
  offer: string;
  urgency: string;
  message: string;
  mood: string;
  camera: string;
  promptId: string;
  seconds: number;
  scenes: number;
};
export type Search = Kept & {
  name: string;
  words: string;
  without: string[];
  country: string;
  topic: string;
  page: string;
  repeat: "" | "daily" | "weekly";
  most: number;
  running: boolean;
};
export type SearchAd = {
  headlines: string[];
  descriptions: string[];
  path1: string;
  path2: string;
};
export type SearchPart = {
  ads: SearchAd[];
  keywords: Keyword[];
  negatives: Keyword[];
  partners: boolean;
  political: boolean;
};
export type SearchRow = Kept & {
  name: string;
  words: string;
  without: string[];
  country: string;
  topic: string;
  page: string;
  repeat: string;
  most: number;
  running: boolean;
  last: ResearchRun | null;
  nextAt: string | null;
};
export type SetRow = {
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  id: string;
  name: string;
  campaignId: string;
  campaign: string;
  state: CampaignState;
  goal: string;
  budget: number | null;
  budgetKind: string;
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type Settings = {
  revision: number;
  storageMb: number;
  limits: Limit[];
  stopAtLimit: boolean;
  approval: Approval;
  checkPages: boolean;
  pace: Pace;
  tracking: string;
  accountTracking: Record<string, string>;
  patterns: PatternLimits;
  wear: WearRules;
  import: ImportRules;
};
export type Settlement = {
  found: string;
};
export type Shape = {
  id: string;
  name: string;
  ratio: string;
  wide: number;
  high: number;
};
export type Side = {
  name: string;
  ids: string[];
};
export type SideNow = {
  name: string;
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  value: unknown;
  low: unknown;
  high: unknown;
};
export type SignInStart = {
  url: string;
};
export type SiteGoals = {
  id: string;
  name: string;
  goals: string[];
  clicks: boolean;
};
export type Source = Kept & {
  name: string;
  from: "site" | "webhook";
  site: string;
  goal: string;
  counts: "lead" | "purchase" | "customer";
  value: number;
  currency: string;
  targets: Target[];
  consent: boolean;
};
export type SourceRow = Kept & {
  name: string;
  from: string;
  site: string;
  goal: string;
  counts: string;
  value: number;
  currency: string;
  targets: Target[];
  consent: boolean;
  address: boolean;
  leads: number;
  purchases: number;
  customers: number;
  traced: number;
  sent: number;
  refused: number;
  lastAt: string | null;
};
export type Sources = {
  sources: SourceRow[];
  sites: SiteGoals[];
  manage: boolean;
};
export type SpeakInput = {
  voice: Voice;
  text: string;
  name: string;
};
export type Step = {
  key: string;
  kind: string;
  title: string;
  state: "waiting" | "sending" | "done" | "failed" | "unsure";
  result: string;
  message: string;
  sentAt: string | null;
  once: boolean;
  level?: string;
  target?: string;
};
export type StopInput = {
  stop: boolean;
  reason: string;
};
export type Stopped = {
  brakes: Brakes;
  campaigns: number;
};
export type Style = Kept & {
  name: string;
  category: string;
  description: string;
  bestFor: string[];
  layout: string;
  why: string;
  mood: string;
  lighting: string;
  composition: string;
  look: string;
  prompt: string;
  caution: string;
};
export type StyleIdea = {
  idea: string;
  assetId: string;
  count: number;
};
export type Target = {
  accountId: string;
  id: string;
  name: string;
  event: string;
};
export type Topic = Kept & {
  name: string;
  about: string;
};
export type Trait = {
  field: string;
  value: string;
};
export type Video = Kept & {
  name: string;
  brandId: string;
  sizes: string[];
  scenes: Scene[];
  voice: Voice;
  captions: boolean;
  music: string;
  musicVolume: number;
  button: string;
  made: string[];
};
export type View = Kept & {
  name: string;
  about: string;
  columns: string[];
  by: "ad" | "set" | "campaign" | "day";
  days: number;
  sort: string;
  dir: "asc" | "desc";
  state: string;
  event: string;
  network: NetworkId | "";
  schedule: "" | "daily" | "weekly" | "monthly";
  ready: boolean;
};
export type ViewList = {
  views: View[];
  columns: Column[];
  schedule: boolean;
};
export type Voice = {
  provider: string;
  model: string;
  name: string;
  style: string;
};
export type WearRules = {
  frequency: number;
  drop: number;
};
export type Worn = {
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  id: string;
  name: string;
  assetId: string;
  frequency: number | null;
  rate: number;
  before: number;
  spend: number;
  why: string;
};
export type ZipResult = {
  assets: Asset[];
  skipped: string[];
};
/** Speaker is an AI provider that reads texts aloud. */
export type Speaker = {
  provider: string;
  title: string;
  locality: string;
  models: string[];
  voices: string[];
  usable: boolean;
  why?: string;
};
