package assistantnode

import (
	"context"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskBoard struct{}

func (taskBoard) CheckStart(ctx context.Context, scope native.ProjectTaskBoardScope, task protocol.RequestID) (bool, error) {
	return assistant.NewStore(scope.ProfileDir).CheckProjectTaskStart(ctx, scope.Node, scope.Project, task)
}

func (taskBoard) CreateTodo(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.CreateProjectTodoInput) (any, error) {
	input.Project = scope.Project
	return assistant.NewStore(scope.ProfileDir).CreateProjectTaskCard(ctx, scope.Node, input)
}

func (taskBoard) AssignOwner(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.AssignProjectTaskOwnerInput) (any, error) {
	input.Project = scope.Project
	return assistant.NewStore(scope.ProfileDir).AssignProjectTaskOwner(ctx, scope.Node, input)
}

func (taskBoard) ReadProject(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.ReadProjectTaskInput) (any, error) {
	input.Project = &scope.Project
	page, err := assistant.NewStore(scope.ProfileDir).ReadProjectTaskCards(ctx, scope.Node, input)
	if err != nil {
		return nil, err
	}
	return struct {
		assistant.ProjectTaskCards
		Teams []native.ProjectTaskOwnerChoice `json:"teams"`
		Roles []native.ProjectTaskOwnerChoice `json:"roles"`
		Human bool                            `json:"human"`
	}{page, scope.Teams, scope.Roles, true}, nil
}
