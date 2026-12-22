resource "burst_custom_emoji" "shipit" {
  shortcode  = "shipit"
  image_file = "${path.module}/emoji/shipit.png"
}
