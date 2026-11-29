package server

// Битовые права ролей. Владелец сервера неявно обладает всеми правами.
const (
	PermViewChannels   int64 = 1 << 0 // просмотр каналов и истории
	PermSendMessages   int64 = 1 << 1 // отправка сообщений
	PermManageMessages int64 = 1 << 2 // удаление чужих сообщений
	PermManageChannels int64 = 1 << 3 // создание/переименование/удаление каналов
	PermKickMembers    int64 = 1 << 4 // кик участников
	PermBanMembers     int64 = 1 << 5 // бан/разбан участников
	PermMuteMembers    int64 = 1 << 6 // мут (временная блокировка чата)
	PermManageRoles    int64 = 1 << 7 // создание ролей и назначение ролей
	PermAdministrator  int64 = 1 << 8 // все права
)

// PermAll — маска всех прав.
const PermAll int64 = PermViewChannels | PermSendMessages | PermManageMessages |
	PermManageChannels | PermKickMembers | PermBanMembers | PermMuteMembers |
	PermManageRoles | PermAdministrator

// PermDefault — права роли по умолчанию («Участник»).
const PermDefault int64 = PermViewChannels | PermSendMessages

// hasPerm проверяет бит права с учётом флага администратора.
func hasPerm(perms, want int64) bool {
	return perms&PermAdministrator != 0 || perms&want != 0
}

// permsFor вычисляет суммарные права участника в гильдии.
func (s *Server) permsFor(g *Guild, userID int64) (int64, error) {
	if g.OwnerID == userID {
		return PermAll, nil
	}
	roles, err := s.db.Roles(g.ID)
	if err != nil {
		return 0, err
	}
	assigned, err := s.db.MemberRoleIDs(g.ID, userID)
	if err != nil {
		return 0, err
	}
	set := make(map[int64]bool, len(assigned))
	for _, id := range assigned {
		set[id] = true
	}
	var perms int64
	for _, r := range roles {
		if r.IsDefault || set[r.ID] {
			perms |= r.Permissions
		}
	}
	return perms, nil
}
