package session

import (
	"strings"

	"github.com/hanchuanchuan/goInception/ast"
)

// cteScope 一个WITH子句定义的公共表达式(CTE), 按小写名称索引为虚拟表
type cteScope struct {
	with   *ast.WithClause
	tables map[string]*TableInfo
}

// enterWith 进入WITH子句的作用域, 返回值用于退出作用域.
// 在作用域内, 未指定库名且与CTE同名的表引用都解析为CTE(见getTableFromCache),
// 不再当作实体表去查表结构, 其余审核(where条件、列、explain等)照常进行.
// check为true时同时审核每个CTE的查询体(其中引用的实体表、列是否存在).
func (s *session) enterWith(with *ast.WithClause, check bool) func() {
	if with == nil || len(with.CTEs) == 0 {
		return func() {}
	}
	// 同一个WITH子句可能经多条路径进入(如insert select先取列数再审核), 只登记一次
	for _, scope := range s.cteScopes {
		if scope.with == with {
			return func() {}
		}
	}

	scope := &cteScope{with: with, tables: make(map[string]*TableInfo, len(with.CTEs))}
	s.cteScopes = append(s.cteScopes, scope)

	for _, cte := range with.CTEs {
		name := cte.Name.L
		// 递归CTE的查询体可以引用自身, 先登记一个列未知的占位表
		if with.IsRecursive {
			scope.tables[name] = &TableInfo{Name: cte.Name.O, IsCte: true}
		}

		var query ast.ResultSetNode
		if cte.Query != nil {
			query = cte.Query.Query
		}
		if check && query != nil {
			s.checkSelectItem(query, nil, false, "")
		}

		var cols []string
		if len(cte.ColNameList) > 0 {
			for _, c := range cte.ColNameList {
				cols = append(cols, c.O)
			}
		} else if query != nil {
			cols = s.getSubSelectColumns(query)
		}
		scope.tables[name] = newCteTable(cte.Name.O, cols)
	}

	return func() {
		for i := len(s.cteScopes) - 1; i >= 0; i-- {
			if s.cteScopes[i] == scope {
				s.cteScopes = append(s.cteScopes[:i], s.cteScopes[i+1:]...)
				break
			}
		}
	}
}

// newCteTable 按CTE的列构造虚拟表. 列无法确定时(如select *来自未知结构)标记IsCte, 跳过列检查
func newCteTable(name string, cols []string) *TableInfo {
	if len(cols) == 0 {
		return &TableInfo{Name: name, IsCte: true}
	}
	fields := make([]FieldInfo, len(cols))
	for i, c := range cols {
		fields[i].Table = name
		fields[i].Field = c
	}
	return &TableInfo{Name: name, Fields: fields}
}

// lookupCte 从内向外查找当前可见的同名CTE, 返回副本(调用方会修改AsName)
func (s *session) lookupCte(name string) *TableInfo {
	name = strings.ToLower(name)
	for i := len(s.cteScopes) - 1; i >= 0; i-- {
		if t, ok := s.cteScopes[i].tables[name]; ok {
			return t.copy()
		}
	}
	return nil
}

// withOf 返回select/union语句上的WITH子句
func withOf(node ast.ResultSetNode) *ast.WithClause {
	switch x := node.(type) {
	case *ast.SelectStmt:
		return x.With
	case *ast.SetOprStmt:
		if x.With != nil {
			return x.With
		}
		if x.SelectList != nil {
			return x.SelectList.With
		}
	}
	return nil
}
