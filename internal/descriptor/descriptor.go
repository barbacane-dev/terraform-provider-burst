// Package descriptor describes the Burst resources the provider manages.
// tools/burstgen writes values of these types from the OpenAPI spec; the
// engine reads them.
package descriptor

import "strings"

// Type is how an attribute is held in Terraform.
type Type string

// Attribute types.
const (
	String   Type = "string"
	Int      Type = "int"
	Bool     Type = "bool"
	DateTime Type = "datetime" // RFC 3339 string, compared as an instant
)

// Mode is who sets an attribute.
type Mode string

// Attribute modes.
const (
	Required Mode = "required" // set in configuration
	Optional Mode = "optional" // set in configuration, or by Burst when left out
	Computed Mode = "computed" // set by Burst only
)

// Attribute is one attribute of a resource.
type Attribute struct {
	Name           string // Terraform name
	JSON           string // API field name; empty for a value carried only in the path
	Type           Type
	Mode           Mode
	Default        any  // string or bool the create request defaults to
	InCreate       bool // accepted by the create request
	InUpdate       bool // accepted by the update request
	ForceNew       bool // can only be set when the object is created
	UpdateRequired bool // the update request requires it, so it is always sent
	CreateOnly     bool // returned only by the create response, then kept from state
	Sensitive      bool
	Volatile       bool // Burst changes it without a change to the configuration
	Enum           []string
	MinLength      int
	MaxLength      int
	Pattern        string
	Description    string
	// ReadDescription describes the attribute in a data source, when the
	// response's description differs from the request's in Description.
	ReadDescription string
}

// Operation is one API operation of a resource.
type Operation struct {
	ID          string
	Method      string
	Path        string
	ContentType string // request body media type; empty without a body
	Paged       bool   // a list that takes a cursor and returns the next one
}

// Parent is a path parameter naming an object the resource belongs to, such
// as the channel of a membership.
type Parent struct {
	Param     string // path parameter name
	Attribute string // Terraform attribute holding it
}

// Resource is one resource marked with x-burst-resource in the spec.
type Resource struct {
	Name        string // Terraform type suffix: burst_<Name>
	Description string
	Parents     []Parent
	IDParam     string // path parameter naming the object in its own paths
	IDField     string // response field holding the object's identifier
	Create      *Operation
	Read        *Operation
	Update      *Operation
	Delete      *Operation
	List        *Operation
	Attributes  []Attribute
	Hooks       bool // part of the lifecycle is written by hand

	DataSource            bool
	DataSourceDescription string
	Lookup                []string // attributes the data source finds the object by, besides id
}

// Managed reports whether the resource can be created, read and deleted.
func (r *Resource) Managed() bool {
	return r.Create != nil && r.Read != nil && r.Delete != nil
}

// Attribute returns the attribute named name, or nil.
func (r *Resource) Attribute(name string) *Attribute {
	for i := range r.Attributes {
		if r.Attributes[i].Name == name {
			return &r.Attributes[i]
		}
	}
	return nil
}

// Composite reports whether the Terraform id joins the parents' IDs with the
// object's, which is the case when the object has no identifier of its own.
func (r *Resource) Composite() bool { return r.IDField != "id" && len(r.Parents) > 0 }

// IDAttribute is the Terraform attribute holding the object's identifier.
func (r *Resource) IDAttribute() string {
	if r.IDField == "id" {
		return "id"
	}
	return SnakeCase(r.IDField)
}

// SnakeCase turns an API field name into a Terraform attribute name:
// displayName becomes display_name.
func SnakeCase(s string) string {
	var b strings.Builder
	for i, c := range s {
		if c >= 'A' && c <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(c + 'a' - 'A')
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}
