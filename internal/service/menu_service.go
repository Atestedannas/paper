package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MenuService 菜单服务接口
type MenuService interface {
	// 创建菜单
	CreateMenu(menu *model.MenuCreateRequest) (*model.Menu, error)

	// 更新菜单
	UpdateMenu(id uuid.UUID, menu *model.MenuUpdateRequest) (*model.Menu, error)

	// 删除菜单
	DeleteMenu(id uuid.UUID) error

	// 获取菜单详情
	GetMenuByID(id uuid.UUID) (*model.Menu, error)

	// 获取所有菜单
	GetAllMenus() ([]model.Menu, error)

	// 获取菜单树
	GetMenuTree() ([]model.MenuTreeResponse, error)

	// 获取用户菜单树
	GetUserMenuTree(userID uuid.UUID) ([]model.MenuTreeResponse, error)

	// 为角色分配菜单
	AssignMenusToRole(roleID uuid.UUID, menuIDs []uuid.UUID) error

	// 获取角色菜单
	GetRoleMenus(roleID uuid.UUID) ([]model.Menu, error)

	// 从角色移除菜单
	RemoveMenuFromRole(roleID uuid.UUID, menuID uuid.UUID) error
}

type menuService struct {
	db *gorm.DB
}

// NewMenuService 创建菜单服务实例
func NewMenuService() MenuService {
	return &menuService{
		db: database.DB,
	}
}

// CreateMenu 创建菜单（存在父菜单时在事务内锁定父菜单行，防并发删父建子竞态）
func (s *menuService) CreateMenu(req *model.MenuCreateRequest) (*model.Menu, error) {
	menu := &model.Menu{
		ID:         uuid.New(),
		ParentID:   req.ParentID,
		Name:       req.Name,
		Title:      req.Title,
		Icon:       req.Icon,
		Path:       req.Path,
		Component:  req.Component,
		SortOrder:  req.SortOrder,
		MenuType:   req.MenuType,
		Permission: req.Permission,
		Visible:    req.Visible,
		KeepAlive:  req.KeepAlive,
		Redirect:   req.Redirect,
		Meta:       convertToJSON(req.Meta),
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if req.ParentID != nil && *req.ParentID != uuid.Nil {
			var parent model.Menu
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&parent, *req.ParentID).Error; err != nil {
				return fmt.Errorf("父菜单不存在：%w", err)
			}
		}
		if err := tx.Create(menu).Error; err != nil {
			return fmt.Errorf("创建菜单失败：%w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return menu, nil
}

// UpdateMenu 更新菜单
func (s *menuService) UpdateMenu(id uuid.UUID, req *model.MenuUpdateRequest) (*model.Menu, error) {
	var menu model.Menu
	if err := s.db.First(&menu, id).Error; err != nil {
		return nil, fmt.Errorf("菜单不存在：%w", err)
	}

	// 更新字段
	if req.ParentID != nil {
		menu.ParentID = req.ParentID
	}
	if req.Name != "" {
		menu.Name = req.Name
	}
	if req.Title != "" {
		menu.Title = req.Title
	}
	if req.Icon != "" {
		menu.Icon = req.Icon
	}
	if req.Path != "" {
		menu.Path = req.Path
	}
	if req.Component != "" {
		menu.Component = req.Component
	}
	if req.SortOrder != 0 {
		menu.SortOrder = req.SortOrder
	}
	if req.MenuType != "" {
		menu.MenuType = req.MenuType
	}
	if req.Permission != "" {
		menu.Permission = req.Permission
	}
	if req.Visible {
		menu.Visible = req.Visible
	}
	if req.KeepAlive {
		menu.KeepAlive = req.KeepAlive
	}
	if req.Redirect != "" {
		menu.Redirect = req.Redirect
	}
	if req.Meta != nil {
		menu.Meta = convertToJSON(req.Meta)
	}

	if err := s.db.Save(&menu).Error; err != nil {
		return nil, fmt.Errorf("更新菜单失败：%w", err)
	}

	return &menu, nil
}

// DeleteMenu 删除菜单（事务内加行锁再校验子菜单，消除 Count-then-Delete 竞态）
func (s *menuService) DeleteMenu(id uuid.UUID) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var menu model.Menu
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&menu, id).Error; err != nil {
			return fmt.Errorf("菜单不存在：%w", err)
		}

		// 检查是否有子菜单
		var count int64
		if err := tx.Model(&model.Menu{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
			return fmt.Errorf("检查子菜单失败：%w", err)
		}

		if count > 0 {
			return fmt.Errorf("存在子菜单，无法删除")
		}

		if err := tx.Delete(&menu).Error; err != nil {
			return fmt.Errorf("删除菜单失败：%w", err)
		}

		return nil
	})
}

// GetMenuByID 获取菜单详情
func (s *menuService) GetMenuByID(id uuid.UUID) (*model.Menu, error) {
	var menu model.Menu
	if err := s.db.Preload("Roles").First(&menu, id).Error; err != nil {
		return nil, fmt.Errorf("获取菜单失败：%w", err)
	}

	return &menu, nil
}

// GetAllMenus 获取所有菜单
func (s *menuService) GetAllMenus() ([]model.Menu, error) {
	var menus []model.Menu
	if err := s.db.Order("sort_order ASC").Find(&menus).Error; err != nil {
		return nil, fmt.Errorf("获取菜单列表失败：%w", err)
	}

	return menus, nil
}

// GetMenuTree 获取菜单树
func (s *menuService) GetMenuTree() ([]model.MenuTreeResponse, error) {
	var menus []model.Menu
	if err := s.db.Order("parent_id, sort_order ASC").Find(&menus).Error; err != nil {
		return nil, fmt.Errorf("获取菜单列表失败：%w", err)
	}

	return s.buildMenuTree(menus, uuid.Nil), nil
}

// GetUserMenuTree 获取用户菜单树（优先严格使用 role_menus 显式分配；未分配时回退到非空权限匹配）
func (s *menuService) GetUserMenuTree(userID uuid.UUID) ([]model.MenuTreeResponse, error) {
	// 获取用户所有角色
	var user model.User
	if err := s.db.First(&user, userID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return []model.MenuTreeResponse{}, nil
		}
		return nil, fmt.Errorf("获取用户失败：%w", err)
	}

	// 获取所有菜单
	var allMenus []model.Menu
	if err := s.db.Order("sort_order ASC, parent_id ASC").Find(&allMenus).Error; err != nil {
		return nil, fmt.Errorf("获取所有菜单失败：%w", err)
	}

	// 仅 super_admin 直接返回全量可见菜单
	superAdminRoleCodes := map[string]bool{"super_admin": true}
	if superAdminRoleCodes[strings.ToLower(strings.TrimSpace(user.Role))] {
		return s.buildVisibleMenuTree(allMenus), nil
	}

	var roles []model.Role
	if s.db.Migrator().HasTable("user_roles") && s.db.Migrator().HasTable("roles") {
		if err := s.db.Model(&user).Association("Roles").Find(&roles); err != nil {
			return nil, fmt.Errorf("获取用户角色失败：%w", err)
		}
	}

	roleIDs := make([]uuid.UUID, 0, len(roles))
	for _, role := range roles {
		if superAdminRoleCodes[strings.ToLower(strings.TrimSpace(role.Code))] {
			return s.buildVisibleMenuTree(allMenus), nil
		}
		roleIDs = append(roleIDs, role.ID)
	}

	menuByID := make(map[uuid.UUID]model.Menu, len(allMenus))
	for _, menu := range allMenus {
		menuByID[menu.ID] = menu
	}

	// ① 若存在 role_menus 且角色已显式分配菜单，严格以 role_menus 作为唯一菜单来源
	assignedIDs := make(map[uuid.UUID]bool)
	if len(roleIDs) > 0 && s.db.Migrator().HasTable("role_menus") {
		var rows []uuid.UUID
		if err := s.db.Table("role_menus").
			Where("role_id IN ?", roleIDs).
			Pluck("menu_id", &rows).Error; err != nil {
			return nil, fmt.Errorf("获取角色菜单关联失败：%w", err)
		}
		for _, id := range rows {
			assignedIDs[id] = true
		}
	}

	selectedIDs := make(map[uuid.UUID]bool)
	addWithAncestors := func(menu model.Menu) {
		if !menu.Visible || menu.MenuType == "api" {
			return
		}
		cur := menu
		for {
			if selectedIDs[cur.ID] {
				break
			}
			selectedIDs[cur.ID] = true
			if cur.ParentID == nil || *cur.ParentID == uuid.Nil {
				break
			}
			parent, ok := menuByID[*cur.ParentID]
			if !ok || !parent.Visible {
				break
			}
			cur = parent
		}
	}

	if len(assignedIDs) > 0 {
		for _, menu := range allMenus {
			if assignedIDs[menu.ID] {
				addWithAncestors(menu)
			}
		}
		// 同时补充用户直接分配权限（user_permissions）对应的非空权限菜单
		if s.db.Migrator().HasTable("user_permissions") && s.db.Migrator().HasTable("permissions") {
			var directCodes []string
			if err := s.db.Table("permissions").
				Select("permissions.code").
				Joins("JOIN user_permissions ON user_permissions.permission_id = permissions.id").
				Where("user_permissions.user_id = ?", userID).
				Pluck("permissions.code", &directCodes).Error; err == nil && len(directCodes) > 0 {
				codeSet := make(map[string]struct{}, len(directCodes))
				for _, c := range directCodes {
					if trimmed := strings.TrimSpace(c); trimmed != "" {
						codeSet[trimmed] = struct{}{}
					}
				}
				for _, menu := range allMenus {
					if menu.Permission != "" {
						if _, ok := codeSet[menu.Permission]; ok {
							addWithAncestors(menu)
						}
					}
				}
			}
		}
	} else {
		// ② 兼容旧数据 / 无 role_menus 表场景：严格按非空 permission 匹配（不再无条件放行空权限菜单）
		rbacService, err := NewRBACService()
		if err != nil {
			return nil, fmt.Errorf("初始化 RBAC 服务失败：%w", err)
		}
		permissions, err := rbacService.GetUserPermissions(userID)
		if err != nil {
			return nil, fmt.Errorf("获取用户权限失败：%w", err)
		}
		permissionCodes := make(map[string]struct{}, len(permissions))
		for _, permission := range permissions {
			if trimmed := strings.TrimSpace(permission.Code); trimmed != "" {
				permissionCodes[trimmed] = struct{}{}
			}
		}
		for _, menu := range allMenus {
			if menu.Permission == "" {
				continue
			}
			if _, allowed := permissionCodes[menu.Permission]; allowed {
				addWithAncestors(menu)
			}
		}
	}

	if len(selectedIDs) == 0 {
		return []model.MenuTreeResponse{}, nil
	}

	accessibleMenus := make([]model.Menu, 0, len(selectedIDs))
	for _, menu := range allMenus {
		if selectedIDs[menu.ID] {
			accessibleMenus = append(accessibleMenus, menu)
		}
	}
	return s.buildMenuTree(accessibleMenus, uuid.Nil), nil
}

func (s *menuService) buildVisibleMenuTree(menus []model.Menu) []model.MenuTreeResponse {
	visible := make([]model.Menu, 0, len(menus))
	for _, menu := range menus {
		if menu.Visible && menu.MenuType != "api" {
			visible = append(visible, menu)
		}
	}
	return s.buildMenuTree(visible, uuid.Nil)
}

// AssignMenusToRole 为角色分配菜单，并在同一事务内自动联动同步对应的 role_permissions，
// 确保“分配了菜单 -> 菜单立即显示 且 页面接口不会 403”。
func (s *menuService) AssignMenusToRole(roleID uuid.UUID, menuIDs []uuid.UUID) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var role model.Role
		if err := tx.First(&role, roleID).Error; err != nil {
			return fmt.Errorf("角色不存在：%w", err)
		}

		// 查询旧菜单绑定的权限码集合
		oldPermCodes := map[string]struct{}{}
		if tx.Migrator().HasTable("role_menus") {
			var oldMenus []model.Menu
			if err := tx.Joins("JOIN role_menus ON role_menus.menu_id = menus.id").
				Where("role_menus.role_id = ?", roleID).
				Find(&oldMenus).Error; err == nil {
				for _, m := range oldMenus {
					if code := strings.TrimSpace(m.Permission); code != "" {
						oldPermCodes[code] = struct{}{}
					}
				}
			}
		}

		// 清空并写入新的 role_menus
		if err := tx.Where("role_id = ?", roleID).Delete(&model.RoleMenu{}).Error; err != nil {
			return fmt.Errorf("清除旧菜单关联失败：%w", err)
		}

		var newMenus []model.Menu
		if len(menuIDs) > 0 {
			if err := tx.Where("id IN ?", menuIDs).Find(&newMenus).Error; err != nil {
				return fmt.Errorf("获取菜单列表失败：%w", err)
			}
			for _, m := range newMenus {
				rm := model.RoleMenu{RoleID: roleID, MenuID: m.ID}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rm).Error; err != nil {
					return fmt.Errorf("分配菜单失败：%w", err)
				}
			}
		}

		// 若不存在 permissions / role_permissions 表（精简测试库），跳过权限联动
		if !tx.Migrator().HasTable("permissions") || !tx.Migrator().HasTable("role_permissions") {
			return nil
		}

		newPermCodes := map[string]string{}
		for _, m := range newMenus {
			if code := strings.TrimSpace(m.Permission); code != "" {
				newPermCodes[code] = m.Title
			}
		}

		// 新增菜单权限：自动确保 permissions 记录存在并加入 role_permissions
		for code, title := range newPermCodes {
			var perm model.Permission
			err := tx.Where("code = ?", code).First(&perm).Error
			if err != nil {
				if err != gorm.ErrRecordNotFound {
					return fmt.Errorf("查询权限 %s 失败：%w", code, err)
				}
				name := title
				if name == "" {
					name = code
				}
				perm = model.Permission{
					ID:           uuid.New(),
					Name:         name,
					Code:         code,
					ResourceType: "api",
					Method:       "*",
					Path:         "",
					Description:  "由菜单分配自动同步",
				}
				if err := tx.Create(&perm).Error; err != nil {
					return fmt.Errorf("自动创建权限 %s 失败：%w", code, err)
				}
			}
			rp := model.RolePermission{RoleID: roleID, PermissionID: perm.ID}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rp).Error; err != nil {
				return fmt.Errorf("同步角色权限 %s 失败：%w", code, err)
			}
		}

		// 被取消勾选的旧菜单权限：从 role_permissions 中移除（避免已撤销菜单仍留有接口权限）
		for oldCode := range oldPermCodes {
			if _, stillUsed := newPermCodes[oldCode]; stillUsed {
				continue
			}
			var perm model.Permission
			if err := tx.Where("code = ?", oldCode).First(&perm).Error; err == nil {
				if err := tx.Where("role_id = ? AND permission_id = ?", roleID, perm.ID).Delete(&model.RolePermission{}).Error; err != nil {
					return fmt.Errorf("移除旧菜单权限 %s 失败：%w", oldCode, err)
				}
			}
		}

		return nil
	})
}

// GetRoleMenus 获取角色菜单
func (s *menuService) GetRoleMenus(roleID uuid.UUID) ([]model.Menu, error) {
	var role model.Role
	if err := s.db.Preload("Menus").First(&role, roleID).Error; err != nil {
		return nil, fmt.Errorf("角色不存在：%w", err)
	}

	return role.Menus, nil
}

// RemoveMenuFromRole 从角色移除菜单
func (s *menuService) RemoveMenuFromRole(roleID uuid.UUID, menuID uuid.UUID) error {
	var role model.Role
	if err := s.db.First(&role, roleID).Error; err != nil {
		return fmt.Errorf("角色不存在：%w", err)
	}

	var menu model.Menu
	if err := s.db.First(&menu, menuID).Error; err != nil {
		return fmt.Errorf("菜单不存在：%w", err)
	}

	if err := s.db.Model(&role).Association("Menus").Delete(&menu); err != nil {
		return fmt.Errorf("移除菜单失败：%w", err)
	}

	return nil
}

// buildMenuTree 构建菜单树（添加 menu: true 标记到 meta）
func (s *menuService) buildMenuTree(menus []model.Menu, parentID uuid.UUID) []model.MenuTreeResponse {
	tree := make([]model.MenuTreeResponse, 0)

	for _, menu := range menus {
		// 如果是顶级菜单或者父菜单匹配
		if (menu.ParentID == nil && parentID == uuid.Nil) ||
			(menu.ParentID != nil && *menu.ParentID == parentID) {

			// 读取现有 meta
			var metaMap map[string]interface{}
			if menu.Meta != nil {
				json.Unmarshal(menu.Meta, &metaMap)
			}
			if metaMap == nil {
				metaMap = make(map[string]interface{})
			}

			// 添加 menu: true 标记（关键！前端需要这个字段来判断是否为菜单）
			metaMap["menu"] = true

			// 转换为 JSON
			metaJSON, _ := json.Marshal(metaMap)

			node := model.MenuTreeResponse{
				ID:         menu.ID,
				ParentID:   menu.ParentID,
				Name:       menu.Name,
				Title:      menu.Title,
				Icon:       menu.Icon,
				Path:       menu.Path,
				Component:  menu.Component,
				SortOrder:  menu.SortOrder,
				MenuType:   menu.MenuType,
				Permission: menu.Permission,
				Visible:    menu.Visible,
				KeepAlive:  menu.KeepAlive,
				Redirect:   menu.Redirect,
				Meta:       datatypes.JSON(metaJSON),
				Children:   s.buildMenuTree(menus, menu.ID),
			}
			tree = append(tree, node)
		}
	}

	return tree
}

// convertToJSON 转换为 JSON
func convertToJSON(data map[string]interface{}) datatypes.JSON {
	if data == nil {
		return nil
	}
	// 使用 json.Marshal 转换
	jsonData, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	return datatypes.JSON(jsonData)
}
