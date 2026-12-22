package resources

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/barbacane-dev/terraform-provider-burst/internal/client"
	"github.com/barbacane-dev/terraform-provider-burst/internal/engine"
)

// maxEmojiBytes is the largest image Burst accepts for a custom emoji.
const maxEmojiBytes = 256 << 10

// customEmojiHooks upload the emoji's image from a file, and replace the
// emoji when the file's content changes.
func customEmojiHooks() *engine.Hooks {
	return &engine.Hooks{
		Attributes: map[string]schema.Attribute{
			"image_file": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Path of the image: PNG, GIF, WebP or SVG, at most 256 KiB.",
			},
			"image_sha256": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "SHA-256 of the image file's content. A change replaces the emoji.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		ModifyPlan: planEmojiImage,
		Create:     createEmoji,
	}
}

// planEmojiImage plans image_sha256 from the file. A different hash from the
// one in state replaces the emoji; an imported emoji, with no hash in
// state, takes the file's hash without being replaced.
func planEmojiImage(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var file types.String
	if resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("image_file"), &file)...); resp.Diagnostics.HasError() {
		return
	}
	if file.IsUnknown() || file.IsNull() {
		return
	}
	_, sum, err := readEmojiImage(file.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("image_file"), "Cannot read the image", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("image_sha256"), sum)...)
	if req.State.Raw.IsNull() {
		return
	}
	var prior types.String
	if resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("image_sha256"), &prior)...); resp.Diagnostics.HasError() {
		return
	}
	if !prior.IsNull() && prior.ValueString() != sum {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("image_sha256"))
	}
}

func createEmoji(ctx context.Context, c *engine.Call, body map[string]any) (map[string]any, error) {
	file, _ := c.Values["image_file"].(types.String)
	data, sum, err := readEmojiImage(file.ValueString())
	if err != nil {
		return nil, err
	}
	// The plan has no hash when the path was unknown at plan time.
	c.Values["image_sha256"] = types.StringValue(sum)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, v := range body {
		if err := w.WriteField(name, fmt.Sprint(v)); err != nil {
			return nil, err
		}
	}
	name := filepath.Base(file.ValueString())
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "image", "filename": name}))
	h.Set("Content-Type", imageType(name, data))
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	resp, err := c.Client.API.CreateCustomEmojiWithBody(ctx, w.FormDataContentType(), bytes.NewReader(buf.Bytes()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return client.Decode(http.MethodPost, c.Path, resp)
}

func readEmojiImage(name string) ([]byte, string, error) {
	data, err := os.ReadFile(name) //nolint:gosec // the image file the configuration names
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxEmojiBytes {
		return nil, "", fmt.Errorf("%s is %d bytes; Burst accepts at most %d", name, len(data), maxEmojiBytes)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

func imageType(name string, data []byte) string {
	if strings.EqualFold(filepath.Ext(name), ".svg") {
		return "image/svg+xml"
	}
	return http.DetectContentType(data)
}
