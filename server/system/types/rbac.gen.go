package types

// This file is auto-generated version 2.
//
// Changes to this file may cause incorrect behavior and will be lost if
// the code is regenerated from <no value>
//

import (
	"fmt"
	"strconv"
)

type (
	// Component struct serves as a virtual resource type for the system component
	//
	// This struct is auto-generated
	Component struct{}
)

var (
	_ = fmt.Printf
	_ = strconv.FormatUint
)

// RbacResource returns string representation of RBAC resource for Application by calling ApplicationRbacResource fn
//
// RBAC resource is in the corteza::system:application/... format
//
// This function is auto-generated
func (r Application) RbacResource() string {
	return ApplicationRbacResource(r.ID)
}

// ApplicationRbacResource returns string representation of RBAC resource for Application
//
// RBAC resource is in the corteza::system:application/... format
//
// This function is auto-generated
func ApplicationRbacResource(id uint64) string {
	cpts := []interface{}{ApplicationResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(ApplicationRbacResourceTpl(), cpts...)

}

func ApplicationRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for ApigwRoute by calling ApigwRouteRbacResource fn
//
// RBAC resource is in the corteza::system:apigw-route/... format
//
// This function is auto-generated
func (r ApigwRoute) RbacResource() string {
	return ApigwRouteRbacResource(r.ID)
}

// ApigwRouteRbacResource returns string representation of RBAC resource for ApigwRoute
//
// RBAC resource is in the corteza::system:apigw-route/... format
//
// This function is auto-generated
func ApigwRouteRbacResource(id uint64) string {
	cpts := []interface{}{ApigwRouteResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(ApigwRouteRbacResourceTpl(), cpts...)

}

func ApigwRouteRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for AuthClient by calling AuthClientRbacResource fn
//
// RBAC resource is in the corteza::system:auth-client/... format
//
// This function is auto-generated
func (r AuthClient) RbacResource() string {
	return AuthClientRbacResource(r.ID)
}

// AuthClientRbacResource returns string representation of RBAC resource for AuthClient
//
// RBAC resource is in the corteza::system:auth-client/... format
//
// This function is auto-generated
func AuthClientRbacResource(id uint64) string {
	cpts := []interface{}{AuthClientResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(AuthClientRbacResourceTpl(), cpts...)

}

func AuthClientRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for DataPrivacyRequest by calling DataPrivacyRequestRbacResource fn
//
// RBAC resource is in the corteza::system:data-privacy-request/... format
//
// This function is auto-generated
func (r DataPrivacyRequest) RbacResource() string {
	return DataPrivacyRequestRbacResource(r.ID)
}

// DataPrivacyRequestRbacResource returns string representation of RBAC resource for DataPrivacyRequest
//
// RBAC resource is in the corteza::system:data-privacy-request/... format
//
// This function is auto-generated
func DataPrivacyRequestRbacResource(id uint64) string {
	cpts := []interface{}{DataPrivacyRequestResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(DataPrivacyRequestRbacResourceTpl(), cpts...)

}

func DataPrivacyRequestRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for Queue by calling QueueRbacResource fn
//
// RBAC resource is in the corteza::system:queue/... format
//
// This function is auto-generated
func (r Queue) RbacResource() string {
	return QueueRbacResource(r.ID)
}

// QueueRbacResource returns string representation of RBAC resource for Queue
//
// RBAC resource is in the corteza::system:queue/... format
//
// This function is auto-generated
func QueueRbacResource(id uint64) string {
	cpts := []interface{}{QueueResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(QueueRbacResourceTpl(), cpts...)

}

func QueueRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for Report by calling ReportRbacResource fn
//
// RBAC resource is in the corteza::system:report/... format
//
// This function is auto-generated
func (r Report) RbacResource() string {
	return ReportRbacResource(r.ID)
}

// ReportRbacResource returns string representation of RBAC resource for Report
//
// RBAC resource is in the corteza::system:report/... format
//
// This function is auto-generated
func ReportRbacResource(id uint64) string {
	cpts := []interface{}{ReportResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(ReportRbacResourceTpl(), cpts...)

}

func ReportRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for Role by calling RoleRbacResource fn
//
// RBAC resource is in the corteza::system:role/... format
//
// This function is auto-generated
func (r Role) RbacResource() string {
	return RoleRbacResource(r.ID)
}

// RoleRbacResource returns string representation of RBAC resource for Role
//
// RBAC resource is in the corteza::system:role/... format
//
// This function is auto-generated
func RoleRbacResource(id uint64) string {
	cpts := []interface{}{RoleResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(RoleRbacResourceTpl(), cpts...)

}

func RoleRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for UserGroup by calling UserGroupRbacResource fn
//
// RBAC resource is in the corteza::system:user-group/... format
//
// This function is auto-generated
func (r UserGroup) RbacResource() string {
	return UserGroupRbacResource(r.ID)
}

// UserGroupRbacResource returns string representation of RBAC resource for UserGroup
//
// RBAC resource is in the corteza::system:user-group/... format
//
// This function is auto-generated
func UserGroupRbacResource(id uint64) string {
	cpts := []interface{}{UserGroupResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(UserGroupRbacResourceTpl(), cpts...)

}

func UserGroupRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for Template by calling TemplateRbacResource fn
//
// RBAC resource is in the corteza::system:template/... format
//
// This function is auto-generated
func (r Template) RbacResource() string {
	return TemplateRbacResource(r.ID)
}

// TemplateRbacResource returns string representation of RBAC resource for Template
//
// RBAC resource is in the corteza::system:template/... format
//
// This function is auto-generated
func TemplateRbacResource(id uint64) string {
	cpts := []interface{}{TemplateResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(TemplateRbacResourceTpl(), cpts...)

}

func TemplateRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for User by calling UserRbacResource fn
//
// RBAC resource is in the corteza::system:user/... format
//
// This function is auto-generated
func (r User) RbacResource() string {
	return UserRbacResource(r.ID)
}

// UserRbacResource returns string representation of RBAC resource for User
//
// RBAC resource is in the corteza::system:user/... format
//
// This function is auto-generated
func UserRbacResource(id uint64) string {
	cpts := []interface{}{UserResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(UserRbacResourceTpl(), cpts...)

}

func UserRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for DalConnection by calling DalConnectionRbacResource fn
//
// RBAC resource is in the corteza::system:dal-connection/... format
//
// This function is auto-generated
func (r DalConnection) RbacResource() string {
	return DalConnectionRbacResource(r.ID)
}

// DalConnectionRbacResource returns string representation of RBAC resource for DalConnection
//
// RBAC resource is in the corteza::system:dal-connection/... format
//
// This function is auto-generated
func DalConnectionRbacResource(id uint64) string {
	cpts := []interface{}{DalConnectionResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(DalConnectionRbacResourceTpl(), cpts...)

}

func DalConnectionRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for VaultItem by calling VaultItemRbacResource fn
//
// RBAC resource is in the corteza::system:vault-item/... format
//
// This function is auto-generated
func (r VaultItem) RbacResource() string {
	return VaultItemRbacResource(r.ID)
}

// VaultItemRbacResource returns string representation of RBAC resource for VaultItem
//
// RBAC resource is in the corteza::system:vault-item/... format
//
// This function is auto-generated
func VaultItemRbacResource(id uint64) string {
	cpts := []interface{}{VaultItemResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(VaultItemRbacResourceTpl(), cpts...)

}

func VaultItemRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for LicenseState by calling LicenseStateRbacResource fn
//
// RBAC resource is in the corteza::system:license-state/... format
//
// This function is auto-generated
func (r LicenseState) RbacResource() string {
	return LicenseStateRbacResource(r.ID)
}

// LicenseStateRbacResource returns string representation of RBAC resource for LicenseState
//
// RBAC resource is in the corteza::system:license-state/... format
//
// This function is auto-generated
func LicenseStateRbacResource(id uint64) string {
	cpts := []interface{}{LicenseStateResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(LicenseStateRbacResourceTpl(), cpts...)

}

func LicenseStateRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for LlmServer by calling LlmServerRbacResource fn
//
// RBAC resource is in the corteza::system:llm-server/... format
//
// This function is auto-generated
func (r LlmServer) RbacResource() string {
	return LlmServerRbacResource(r.ID)
}

// LlmServerRbacResource returns string representation of RBAC resource for LlmServer
//
// RBAC resource is in the corteza::system:llm-server/... format
//
// This function is auto-generated
func LlmServerRbacResource(id uint64) string {
	cpts := []interface{}{LlmServerResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(LlmServerRbacResourceTpl(), cpts...)

}

func LlmServerRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for LlmModel by calling LlmModelRbacResource fn
//
// RBAC resource is in the corteza::system:llm-model/... format
//
// This function is auto-generated
func (r LlmModel) RbacResource() string {
	return LlmModelRbacResource(r.ID)
}

// LlmModelRbacResource returns string representation of RBAC resource for LlmModel
//
// RBAC resource is in the corteza::system:llm-model/... format
//
// This function is auto-generated
func LlmModelRbacResource(id uint64) string {
	cpts := []interface{}{LlmModelResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(LlmModelRbacResourceTpl(), cpts...)

}

func LlmModelRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for AiWorker by calling AiWorkerRbacResource fn
//
// RBAC resource is in the corteza::system:ai-worker/... format
//
// This function is auto-generated
func (r AiWorker) RbacResource() string {
	return AiWorkerRbacResource(r.ID)
}

// AiWorkerRbacResource returns string representation of RBAC resource for AiWorker
//
// RBAC resource is in the corteza::system:ai-worker/... format
//
// This function is auto-generated
func AiWorkerRbacResource(id uint64) string {
	cpts := []interface{}{AiWorkerResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(AiWorkerRbacResourceTpl(), cpts...)

}

func AiWorkerRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for AiWorkerPipeline by calling AiWorkerPipelineRbacResource fn
//
// RBAC resource is in the corteza::system:ai-worker-pipeline/... format
//
// This function is auto-generated
func (r AiWorkerPipeline) RbacResource() string {
	return AiWorkerPipelineRbacResource(r.ID)
}

// AiWorkerPipelineRbacResource returns string representation of RBAC resource for AiWorkerPipeline
//
// RBAC resource is in the corteza::system:ai-worker-pipeline/... format
//
// This function is auto-generated
func AiWorkerPipelineRbacResource(id uint64) string {
	cpts := []interface{}{AiWorkerPipelineResourceType}
	if id != 0 {
		cpts = append(cpts, strconv.FormatUint(id, 10))
	} else {
		cpts = append(cpts, "*")
	}

	return fmt.Sprintf(AiWorkerPipelineRbacResourceTpl(), cpts...)

}

func AiWorkerPipelineRbacResourceTpl() string {
	return "%s/%s"
}

// RbacResource returns string representation of RBAC resource for Component by calling ComponentRbacResource fn
//
// RBAC resource is in the corteza::system/... format
//
// This function is auto-generated
func (r Component) RbacResource() string {
	return ComponentRbacResource()
}

// ComponentRbacResource returns string representation of RBAC resource for Component
//
// RBAC resource is in the corteza::system/ format
//
// This function is auto-generated
func ComponentRbacResource() string {
	return ComponentResourceType + "/"

}

func ComponentRbacResourceTpl() string {
	return "%s"
}
