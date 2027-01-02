// The types of what the app sends. They are only types, so nothing of the generated code runs because of them,
// and the tests need no bindings. The values are in infra/backend.ts.
export type { AddResult, Internet, SettingsState, Update } from '../../../bindings/foxterm/internal/adapter/ui';
export type { Question as EditorQuestion, State as EditorConnections } from '../../../bindings/foxterm/internal/adapter/editorgate';
export type {
	Control,
	DraftCursor,
	DraftOpenArgs,
	DraftPushArgs,
	DraftRequest,
	DraftState,
	DraftUpdate,
	Person,
	Someone
} from '../../../bindings/foxterm/internal/adapter/remote/api';
export type { OrgState as TeamComputer, OwnComputer, Port, State as Computer } from '../../../bindings/foxterm/internal/adapter/remote/client';
export type { ActiveEditor, ActivePort, DeviceInfo, GuestConnection, GuestRequest, ScreenSharing, SwitchState } from '../../../bindings/foxterm/internal/adapter/remote/host';
export type { Name as AgentToolName, Tool as AgentTool } from '../../../bindings/foxterm/internal/domain/agenttools';
export type { Event as AccessEvent } from '../../../bindings/foxterm/internal/domain/access';
export type {
	Access,
	AgentAccess,
	AgentTools,
	BannedSites,
	Browser,
	BrowserUse,
	OwnProfile,
	Profile,
	ProfileAccess
} from '../../../bindings/foxterm/internal/domain/browser';
export type {
	Action as BotAction,
	Change as BotChange,
	ChatView as BotChat,
	Item as BotItem,
	Overview as BotOverview,
	Profile as BotProfile,
	Request as BotRequest,
	Sync as BotSync,
	Tool as BotTool,
	View as BotView
} from '../../../bindings/foxterm/internal/domain/bot';
export type { Overview as CheckOverview, Result as CheckResult, Settings as CheckSettings } from '../../../bindings/foxterm/internal/domain/checks';
export type { Editor } from '../../../bindings/foxterm/internal/domain/editor';
export type { File as ProjectFile, Folder } from '../../../bindings/foxterm/internal/domain/files';
export type { Location, Server, Status as LanguageServers } from '../../../bindings/foxterm/internal/domain/lsp';
export type { Status as ScreenStatus } from '../../../bindings/foxterm/internal/domain/screen';
export type { Answer, Info, Message, Project, Row as SavedRow, SendQuestion, StartOptions, Tile } from '../../../bindings/foxterm/internal/domain/session';
export type { MutedProject, Notifications, Programs, Settings } from '../../../bindings/foxterm/internal/domain/settings';
export type {
	Branch,
	Entry as WorktreeEntry,
	List as WorktreeList,
	Report as WorktreeReport,
	Repos
} from '../../../bindings/foxterm/internal/domain/worktree';
export type { Comparison as BotComparison } from '../../../bindings/foxterm/internal/usecase/bots';
export type { Home, ScreenShare, Share } from '../../../bindings/foxterm/internal/usecase/guests';
export type { Account, InvitationState, Lock, Membership, View as AccountView } from '../../../bindings/foxterm/internal/usecase/orgs';
export type { Exported as WikiExported, Open as WikiOpen, Page as WikiListed, Preview as WikiPreview, Question as WikiQuestion, Saved as WikiSaved, View as WikiView } from '../../../bindings/foxterm/internal/usecase/wiki';
export type { Exported as BoardExported, Open as IssueOpen, Saved as IssueSaved, View as BoardView } from '../../../bindings/foxterm/internal/usecase/board';
export type { Card, Draft as BoardDraft } from '../../../bindings/foxterm/internal/domain/board';
export type { Draft as WikiDraft, Hit as WikiHit } from '../../../bindings/foxterm/internal/domain/wiki';
export type { Mode as SessionMode } from '../../../bindings/foxterm/internal/usecase/sessions';
export type { Board, BoardColumn, BoardLabel, Comment as IssueComment, Device as AccountDevice, Directory, Group, Invitation, Issue, IssueEvent, IssuePart, IssueTrashed, LogEntry, MemberInfo, MoveIssues, NewIssue, Organization, OrganizationDetails, Policy, Server as ServerInfo, WikiPage, WikiRevision, WikiTrashed } from '../../../bindings/foxterm/protocol/api';
